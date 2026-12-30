//go:build unix

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/front"
	"github.com/looptender/looptender/internal/router/heldport"
	"github.com/looptender/looptender/internal/router/loopcert"
)

const (
	routerFrontCertName = "front-cert.pem"
	routerFrontKeyName  = "front-key.pem"
)

const (
	routerCodexPrefix   = "/codex"
	routerCodexUpstream = "https://chatgpt.com/backend-api/codex"
)

func routerRunCommand(e env, args []string) int {
	fs := flag.NewFlagSet("__router-run", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dir := fs.String("dir", "", "the router's private directory")
	accountsDir := fs.String("accounts", "", "optional accounts catalog directory for login reading")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *dir == "" {
		e.errf("usage: __router-run --dir DIR [--accounts DIR]")
		return exitUsage
	}
	var cat *accounts.File
	watch := &catalogWatch{files: []string{filepath.Join(*accountsDir, accounts.FileName), filepath.Join(*accountsDir, accounts.OrderFileName), filepath.Join(*dir, routerStateFileName)}}
	set := []string{}
	if *accountsDir != "" {
		watch.changed()
		f, err := loadRouterCatalog(*accountsDir)
		if err != nil {
			e.errf("router: cannot load accounts catalog: %v", err)
			return exitFailed
		}
		cat = &f
		if st, err := readRouterState(*dir); err == nil {
			set = append(set, st.Accounts...)
		}
	}
	home, _ := os.UserHomeDir()
	handler := buildRouterHandler(*dir, cat, set, home)
	if cat != nil {
		handler.refresh = func() {
			if !watch.changed() {
				return
			}
			f, err := loadRouterCatalog(*accountsDir)
			st, serr := readRouterState(*dir)
			if err == nil && serr == nil {
				handler.update(f, append([]string{}, st.Accounts...))
			}
			handler.keepRestrictions()
		}
	}
	handler.keepRestrictions()
	srv, err := channel.Listen(*dir)
	if err != nil {
		e.errf("router: %v", err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, "router: answering in "+*dir)
	go func() {
		<-e.ctx.Done()
		srv.Close()
	}()
	if err := srv.Serve(handler); err != nil {
		e.errf("router: stopped: %v", err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, "router: stopped")
	return exitOK
}

func routerFrontCommand(e env, args []string) int {
	fs := flag.NewFlagSet("__router-front", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dir := fs.String("dir", "", "the router's private directory")
	port := fs.Int("port", 0, "loopback port to listen on; 0 picks a free one")
	upstream := fs.String("upstream", "https://api.anthropic.com", "the address Claude Code requests are forwarded to")
	codexUpstream := fs.String("codex-upstream", routerCodexUpstream, "the address Codex requests under "+routerCodexPrefix+" are forwarded to")
	useTLS := fs.Bool("tls", false, "serve TLS with the loopback certificate kept in the directory, made there when it is missing or near its end")
	held := fs.Bool("held-port", false, "take the listening socket launchd or systemd holds for the port, and never open it here")
	drain := fs.Duration("drain", 20*time.Second, "how long open requests may finish at a stop")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *dir == "" {
		e.errf("usage: __router-front --dir DIR [--port N] [--upstream URL] [--codex-upstream URL] [--tls] [--held-port]")
		return exitUsage
	}
	u, err := url.Parse(*upstream)
	if err != nil {
		e.errf("front: the upstream address cannot be read")
		return exitUsage
	}
	cu, err := url.Parse(*codexUpstream)
	if err != nil {
		e.errf("front: the Codex upstream address cannot be read")
		return exitUsage
	}
	listen := func() (net.Listener, error) { return net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port)) }
	if *held {
		listen = func() (net.Listener, error) { return heldPortListener(*port) }
	}
	ln, err := listen()
	if err != nil && *held {
		e.errf("front: port %d was not handed over, and it is not opened here: %v", *port, err)
		return exitFailed
	}
	if err != nil {
		e.errf("front: port %d on loopback cannot be listened on", *port)
		return exitFailed
	}
	clients := &pointerStateCache{dir: *dir}
	folder := func() string {
		id, _ := channel.FolderIdentity(*dir)
		return id
	}
	mounts := []front.Mount{{Prefix: routerCodexPrefix, Profile: front.Codex(), Upstream: cu}}
	f, err := front.New(front.Config{Upstream: u, Mounts: mounts, Port: ln.Addr().(*net.TCPAddr).Port, Client: clients.lookup, Folder: folder}, channel.NewClient(*dir))
	if err != nil {
		ln.Close()
		e.errf("front: %v", err)
		return exitFailed
	}
	serve := func() error { return f.Serve(ln) }
	scheme := "http"
	if *useTLS {
		kept := &frontCertificateKeeper{dir: *dir, now: frontClock}
		if _, err := kept.current(); err != nil {
			ln.Close()
			e.errf("front: the loopback certificate could not be made, or written into a directory that is this user's alone")
			return exitFailed
		}
		serve, scheme = func() error { return f.ServeTLS(ln, kept.current) }, "https"
		fmt.Fprintf(e.stdout, "front: its certificate is in %s\n", filepath.Join(*dir, routerFrontCertName))
	}
	fmt.Fprintf(e.stdout, "front: listening on %s://%s\n", scheme, ln.Addr())
	done := make(chan error, 1)
	go func() { done <- serve() }()
	select {
	case err := <-done:
		e.errf("front: stopped: %v", err)
		return exitFailed
	case <-e.ctx.Done():
	}
	ctx, cancel := context.WithTimeout(context.Background(), *drain)
	open, cut := f.Stop(ctx)
	cancel()
	c := f.Counts()
	fmt.Fprintf(e.stdout, "front: stopped; waited for %d open requests, cut %d; decisions missed %d, not asked %d; handshakes %d, failed %d\n", open-cut, cut, c.Missed, c.Skipped, c.Handshakes, c.HandshakesFailed)
	return exitOK
}

var (
	frontClock       = time.Now
	heldPortListener = heldport.Listen
)

type frontCertificateKeeper struct {
	dir  string
	now  func() time.Time
	mu   sync.Mutex
	held *tls.Certificate
}

func (k *frontCertificateKeeper) current() (*tls.Certificate, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	if k.held != nil && !loopcert.Due(*k.held, now) {
		return k.held, nil
	}
	before := k.held
	cert, err := frontCertificate(k.dir, now)
	if err == nil {
		k.held = &cert
	}
	if before != nil && now.Before(before.Leaf.NotAfter) {
		return before, nil
	}
	if k.held == nil {
		return nil, err
	}
	return k.held, nil
}

func frontCertificate(dir string, now time.Time) (tls.Certificate, error) {
	if _, err := channel.CheckDirectory(dir); err != nil {
		return tls.Certificate{}, err
	}
	certPEM, certErr := readFrontFile(dir, routerFrontCertName)
	keyPEM, keyErr := readFrontFile(dir, routerFrontKeyName)
	if certErr == nil && keyErr == nil {
		if cert, err := loopcert.Load(certPEM, keyPEM, now); err == nil {
			return cert, nil
		}
	}
	cert, certPEM, err := loopcert.New(now)
	if err != nil {
		return tls.Certificate{}, err
	}
	if keyPEM, err = loopcert.EncodeKey(cert); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFrontFile(dir, routerFrontKeyName, keyPEM); err != nil {
		return tls.Certificate{}, err
	}
	return cert, writeFrontFile(dir, routerFrontCertName, certPEM)
}

func readFrontFile(dir, name string) ([]byte, error) {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("not a private regular file")
	}
	return io.ReadAll(io.LimitReader(f, 64<<10))
}

func writeFrontFile(dir, name string, content []byte) error {
	if _, err := channel.CheckDirectory(dir); err != nil {
		return err
	}
	return writePrivateBytes(filepath.Join(dir, name), content)
}
