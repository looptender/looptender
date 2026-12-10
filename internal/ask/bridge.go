package ask

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	TokenVar        = "LOOPTENDER_ASK_TOKEN"
	bridgeMaxConns  = 4
	tokenReadWithin = 5 * time.Second
)

type Bridge struct {
	dir   string
	path  string
	token string
	ln    net.Listener
	wg    sync.WaitGroup
}

func OpenBridge(ctx context.Context, tb *Toolbox) (*Bridge, error) {
	dir, err := os.MkdirTemp("", "lt-ask-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	b := &Bridge{dir: dir, path: filepath.Join(dir, "s"), token: hex.EncodeToString(raw)}
	b.ln, err = net.Listen("unix", b.path)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	b.wg.Add(1)
	go b.accept(ctx, tb)
	return b, nil
}

func (b *Bridge) Server(executable string) ToolServer {
	return ToolServer{Command: executable, Args: []string{"ask-tools", "--mcp", "--socket", b.path}, Env: map[string]string{TokenVar: b.token}}
}

func (b *Bridge) Close() {
	_ = b.ln.Close()
	b.wg.Wait()
	_ = os.RemoveAll(b.dir)
}

func (b *Bridge) accept(ctx context.Context, tb *Toolbox) {
	defer b.wg.Done()
	sem := make(chan struct{}, bridgeMaxConns)
	var conns sync.WaitGroup
	defer conns.Wait()
	for {
		c, err := b.ln.Accept()
		if err != nil {
			return
		}
		select {
		case sem <- struct{}{}:
		default:
			c.Close()
			continue
		}
		conns.Add(1)
		go func() {
			defer conns.Done()
			defer func() { <-sem }()
			defer c.Close()
			stop := context.AfterFunc(ctx, func() { c.Close() })
			defer stop()
			b.serveConn(ctx, c, tb)
		}()
	}
}

func (b *Bridge) serveConn(ctx context.Context, c net.Conn, tb *Toolbox) {
	_ = c.SetReadDeadline(time.Now().Add(tokenReadWithin))
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(line)), []byte(b.token)) != 1 {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	_ = tb.Serve(ctx, r, c)
}

func Relay(socket, token string, in io.Reader, out io.Writer) error {
	if token == "" {
		return errors.New("ask-tools: no token")
	}
	c, err := net.Dial("unix", socket)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := io.WriteString(c, token+"\n"); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(out, c)
		done <- err
	}()
	go func() {
		_, _ = io.Copy(c, in)
		if uc, ok := c.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
	}()
	return <-done
}
