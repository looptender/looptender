package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/looptender/looptender/internal/remote"
	"github.com/looptender/looptender/internal/winbatch"
	"tailscale.com/client/local"
	"tailscale.com/envknob"
	"tailscale.com/tailcfg/nodecap"
	"tailscale.com/tsnet"
)

type remoteTransport interface {
	Listener() net.Listener
	Host() string
	Peer(r *http.Request) (remote.Peer, error)
	Public() bool
	Close() error
}

var (
	errRemoteTSEnv      = errors.New("a TS_ environment variable is set; unset it so nothing outside Looptender chooses the tailnet")
	errRemoteLogsNeeded = errors.New("this tailnet requires Tailscale's log uploads, which Looptender turns off for its node; use --transport serve with your own Tailscale app instead")
	errRemoteNoPeer     = errors.New("the connecting tailnet login could not be read")
	remoteControlURL    = ""
	remoteNodeLogf      = func(string, ...any) {}
	remoteHostnameSafe  = regexp.MustCompile(`[^a-z0-9-]+`)
	remoteNodeSettings  = map[string]string{"TS_USE_CACHED_NETMAP": "false", "TS_DEBUG_MAX_QUEUES": "1", "TS_NO_LOGS_NO_SUPPORT": "true"}
)

func remoteTSEnvSet(environ []string) bool {
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		if own, ok := remoteNodeSettings[name]; ok && own == value {
			continue
		}
		if strings.HasPrefix(name, "TS_") {
			return true
		}
	}
	return false
}

func newRemoteNode(state, authKey string) *tsnet.Server {
	for name, value := range remoteNodeSettings {
		envknob.Setenv(name, value)
	}
	return &tsnet.Server{Dir: state, Hostname: remoteNodeName(), AuthKey: authKey, ControlURL: remoteControlURL, Logf: remoteNodeLogf, UserLogf: remoteNodeLogf}
}

func remoteNodeName() string {
	h := strings.ToLower(strings.SplitN(deviceName(), ".", 2)[0])
	h = strings.Trim(remoteHostnameSafe.ReplaceAllString(h, "-"), "-")
	if h == "" {
		return "looptender"
	}
	return cutRunes("looptender-"+h, 63)
}

type nodeTransport struct {
	srv  *tsnet.Server
	lc   *local.Client
	ln   net.Listener
	host string
}

type nodeStatus struct {
	State   string
	AuthURL string
	Host    string
}

func startRemoteNode(ctx context.Context, dir, authKey string, report func(nodeStatus)) (*nodeTransport, error) {
	if remoteTSEnvSet(os.Environ()) {
		return nil, errRemoteTSEnv
	}
	state := filepath.Join(dir, remote.NodeDir)
	if err := os.MkdirAll(state, 0o700); err != nil {
		return nil, err
	}
	srv := newRemoteNode(state, authKey)
	if err := srv.Start(); err != nil {
		return nil, err
	}
	lc, err := srv.LocalClient()
	if err != nil {
		_ = srv.Close()
		return nil, err
	}
	for {
		st, err := lc.StatusWithoutPeers(ctx)
		if err == nil {
			report(nodeStatus{State: st.BackendState, AuthURL: st.AuthURL})
			if st.Self != nil && st.Self.HasCap(nodecap.DataPlaneAuditLogs) {
				_ = srv.Close()
				return nil, errRemoteLogsNeeded
			}
			if st.BackendState == "Running" {
				break
			}
		}
		select {
		case <-ctx.Done():
			_ = srv.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	ln, err := srv.ListenTLS("tcp", ":443")
	if err != nil {
		_ = srv.Close()
		return nil, err
	}
	st, err := lc.StatusWithoutPeers(ctx)
	if err != nil || st.Self == nil {
		_ = ln.Close()
		_ = srv.Close()
		return nil, errors.New("the tailnet node did not report its name")
	}
	host := strings.TrimSuffix(st.Self.DNSName, ".")
	report(nodeStatus{State: st.BackendState, Host: host})
	return &nodeTransport{srv: srv, lc: lc, ln: ln, host: host}, nil
}

func (n *nodeTransport) Listener() net.Listener { return n.ln }
func (n *nodeTransport) Host() string           { return n.host }
func (n *nodeTransport) Public() bool           { return false }

func (n *nodeTransport) Peer(r *http.Request) (remote.Peer, error) {
	who, err := n.lc.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil || who == nil || who.Node == nil || who.UserProfile == nil {
		return remote.Peer{}, errRemoteNoPeer
	}
	return remote.Peer{Login: who.UserProfile.LoginName, Node: who.Node.ComputedName, Addr: r.RemoteAddr, Tagged: who.Node.IsTagged()}, nil
}

func (n *nodeTransport) Close() error {
	_ = n.ln.Close()
	return n.srv.Close()
}

func forgetRemoteNode(ctx context.Context, dir string) error {
	state := filepath.Join(dir, remote.NodeDir)
	if _, err := os.Stat(filepath.Join(state, "tailscaled.state")); err == nil && !remoteTSEnvSet(os.Environ()) {
		srv := newRemoteNode(state, "")
		if srv.Start() == nil {
			if lc, err := srv.LocalClient(); err == nil {
				waitRemoteNodeLogin(ctx, lc, 10*time.Second)
				lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
				_ = lc.Logout(lctx)
				cancel()
			}
			_ = srv.Close()
		}
	}
	return os.RemoveAll(state)
}

func waitRemoteNodeLogin(ctx context.Context, lc *local.Client, limit time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		if st, err := lc.StatusWithoutPeers(ctx); err == nil && st.BackendState != "NoState" {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

const remoteLoginHeader = "Tailscale-User-Login"

type serveTransport struct {
	ln      net.Listener
	host    string
	public  atomic.Bool
	tsRun   func(ctx context.Context, args ...string) ([]byte, error)
	stopped chan struct{}
}

func remoteTailscaleCLI(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "tailscale", args...)
	cmd.Stdout = &out
	winbatch.Quote(cmd)
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type tailscaleSelf struct {
	BackendState string `json:"BackendState"`
	Self         *struct {
		DNSName string `json:"DNSName"`
		UserID  int64  `json:"UserID"`
	} `json:"Self"`
	User map[string]struct {
		LoginName string `json:"LoginName"`
	} `json:"User"`
	CertDomains []string `json:"CertDomains"`
}

type tailscaleDetected struct {
	Installed bool
	Running   bool
	Host      string
	Login     string
	HTTPS     bool
}

func detectTailscale(ctx context.Context, run func(context.Context, ...string) ([]byte, error)) tailscaleDetected {
	out, err := run(ctx, "status", "--json", "--peers=false")
	if err != nil {
		var nf *exec.Error
		return tailscaleDetected{Installed: !errors.As(err, &nf)}
	}
	var st tailscaleSelf
	if json.Unmarshal(out, &st) != nil || st.Self == nil {
		return tailscaleDetected{Installed: true}
	}
	d := tailscaleDetected{Installed: true, Running: st.BackendState == "Running", Host: strings.TrimSuffix(st.Self.DNSName, "."), HTTPS: len(st.CertDomains) > 0}
	if u, ok := st.User[strconv.FormatInt(st.Self.UserID, 10)]; ok {
		d.Login = u.LoginName
	}
	return d
}

func serveFunnelOn(out []byte, host string) bool {
	var st struct {
		AllowFunnel map[string]bool `json:"AllowFunnel"`
	}
	if json.Unmarshal(out, &st) != nil {
		return true
	}
	want := strings.TrimSuffix(host, ".")
	for hp, on := range st.AllowFunnel {
		if !on {
			continue
		}
		h, _, err := net.SplitHostPort(hp)
		if err != nil {
			h = hp
		}
		if strings.EqualFold(strings.TrimSuffix(h, "."), want) {
			return true
		}
	}
	return false
}

func startServeTransport(ctx context.Context, port int, run func(context.Context, ...string) ([]byte, error)) (*serveTransport, error) {
	d := detectTailscale(ctx, run)
	if !d.Running || d.Host == "" {
		return nil, errors.New("tailscale is not running here; start it, or use the default transport")
	}
	ln, err := dockListen(port)
	if err != nil {
		return nil, fmt.Errorf("the loopback port %d is not free: %w", port, err)
	}
	t := &serveTransport{ln: ln, host: d.Host, tsRun: run, stopped: make(chan struct{})}
	t.checkFunnel(ctx)
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.stopped:
				return
			case <-tick.C:
				t.checkFunnel(ctx)
			}
		}
	}()
	return t, nil
}

func (t *serveTransport) checkFunnel(ctx context.Context) {
	out, err := t.tsRun(ctx, "serve", "status", "--json")
	if err != nil {
		t.public.Store(true)
		return
	}
	t.public.Store(serveFunnelOn(out, t.host))
}

func (t *serveTransport) Listener() net.Listener { return t.ln }
func (t *serveTransport) Host() string           { return t.host }
func (t *serveTransport) Public() bool           { return t.public.Load() }

func (t *serveTransport) Peer(r *http.Request) (remote.Peer, error) {
	login := r.Header.Get(remoteLoginHeader)
	if login == "" || len(r.Header.Values(remoteLoginHeader)) != 1 {
		return remote.Peer{}, errRemoteNoPeer
	}
	return remote.Peer{Login: login, Addr: r.RemoteAddr}, nil
}

func (t *serveTransport) Close() error {
	select {
	case <-t.stopped:
	default:
		close(t.stopped)
	}
	return t.ln.Close()
}
