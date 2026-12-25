package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/remote"
)

const (
	remoteSocketName   = "remote.sock"
	remoteDefaultPort  = 47613
	remotePersonRefuse = "refused: run this from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker"
)

var remoteDirFor = func() (string, error) {
	base, err := panelStateBase()
	if err != nil {
		return "", err
	}
	return panelPrivateDirectory(filepath.Join(base, panelDirName(), "remote"), errors.New("the remote directory must be a private path outside Git checkouts"))
}

func studioCommand(e env, args []string) int {
	if len(args) > 0 && args[0] == "remote" {
		return remoteCommand(e, args[1:])
	}
	return runPanelCommand(e, args, "studio")
}

func remoteCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("usage: looptender studio remote <status|enable|serve|pair|devices|revoke|off|forget>")
		return exitUsage
	}
	dir, err := remoteDirFor()
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	rest := args[1:]
	switch args[0] {
	case "status":
		return remoteStatusCommand(e, dir, rest)
	case "enable":
		return remoteEnableCommand(e, dir, rest)
	case "serve":
		return remoteServeCommand(e, dir, rest)
	case "pair":
		return remotePairCommand(e, dir, rest, os.Stdin)
	case "devices":
		return remoteDevicesCommand(e, dir)
	case "revoke":
		return remoteRevokeCommand(e, dir, rest)
	case "off":
		return remoteOffCommand(e, dir, false)
	case "forget":
		return remoteOffCommand(e, dir, true)
	}
	e.errf("studio remote: unknown command %q", args[0])
	return exitUsage
}

func remotePersonOnly(e env) bool {
	if panelCallerKind() != "person" {
		e.errf("studio remote: %s", remotePersonRefuse)
		return false
	}
	return true
}

type remoteStatusOut struct {
	Enabled   bool     `json:"enabled"`
	Transport string   `json:"transport"`
	Host      string   `json:"host,omitempty"`
	Allowed   []string `json:"allowed_logins,omitempty"`
	Serving   bool     `json:"serving"`
	Node      string   `json:"node_state,omitempty"`
	LoginURL  string   `json:"login_url,omitempty"`
	Devices   int      `json:"devices"`
	Locked    string   `json:"sign_in_paused_until,omitempty"`
	AuditLost int      `json:"audit_records_not_written,omitempty"`
	AuditAt   string   `json:"audit_last_not_written_at,omitempty"`
	Tailscale *struct {
		Installed bool   `json:"installed"`
		Running   bool   `json:"running"`
		Host      string `json:"host,omitempty"`
		HTTPS     bool   `json:"https"`
	} `json:"tailscale_app,omitempty"`
}

func remoteStatusCommand(e env, dir string, args []string) int {
	fs := flag.NewFlagSet("studio remote status", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return exitUsage
	}
	st, err := remote.LoadSettings(dir)
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	out := remoteStatusOut{Enabled: st.Enabled, Transport: st.Transport, Host: st.Host, Allowed: st.AllowedLogins}
	if d, err := remote.LoadDevices(dir); err == nil {
		for _, x := range d.Devices {
			if x.Active() {
				out.Devices++
			}
		}
	}
	var live remoteSocketReply
	if remoteAsk(e.ctx, dir, remoteSocketRequest{Op: "status"}, &live) == nil {
		out.Serving, out.Node, out.LoginURL, out.Locked = true, live.Node, live.LoginURL, live.Locked
		out.AuditLost, out.AuditAt = live.AuditLost, live.AuditAt
		if live.Host != "" {
			out.Host = live.Host
		}
	}
	if st.Transport == remote.TransportServe {
		d := detectTailscale(e.ctx, remoteTailscaleCLI)
		out.Tailscale = &struct {
			Installed bool   `json:"installed"`
			Running   bool   `json:"running"`
			Host      string `json:"host,omitempty"`
			HTTPS     bool   `json:"https"`
		}{d.Installed, d.Running, d.Host, d.HTTPS}
	}
	if *asJSON {
		_ = json.NewEncoder(e.stdout).Encode(out)
		return exitOK
	}
	unserved := ""
	if out.Devices > 0 && !remoteCanPair() {
		unserved = ", not served by this build because it cannot pair"
	}
	fmt.Fprintf(e.stdout, "remote: %s, transport %s, %d paired device(s)%s\n", map[bool]string{true: "on", false: "off"}[out.Enabled], out.Transport, out.Devices, unserved)
	if out.Host != "" {
		fmt.Fprintf(e.stdout, "address: https://%s/\n", out.Host)
	}
	if out.Serving {
		fmt.Fprintf(e.stdout, "serving: yes%s\n", remoteNodeLine(out.Node))
	} else if out.Enabled {
		fmt.Fprintln(e.stdout, "serving: no; start it with: looptender studio remote serve")
	}
	if out.LoginURL != "" {
		fmt.Fprintf(e.stdout, "sign the node in to your tailnet: %s\n", out.LoginURL)
	}
	if out.Locked != "" {
		fmt.Fprintf(e.stdout, "remote sign-in is paused after repeated failures until %s\n", out.Locked)
	}
	if out.AuditLost > 0 {
		fmt.Fprintf(e.stdout, "remote audit: %d record(s) could not be written since serving started, the latest at %s; check that remote-audit.jsonl in Looptender's remote directory can be written\n", out.AuditLost, out.AuditAt)
	}
	if t := out.Tailscale; t != nil && out.Enabled && t.Running {
		fmt.Fprintf(e.stdout, "then run: tailscale serve --bg --https=443 http://127.0.0.1:%d\n", remotePortOf(st))
	}
	return exitOK
}

func remoteNodeLine(state string) string {
	if state == "" {
		return ""
	}
	return " (tailnet node " + state + ")"
}

func remotePortOf(st remote.Settings) int {
	if st.ServePort > 0 {
		return st.ServePort
	}
	return remoteDefaultPort
}

type remoteLogins []string

func (l *remoteLogins) String() string     { return strings.Join(*l, ",") }
func (l *remoteLogins) Set(v string) error { *l = append(*l, strings.TrimSpace(v)); return nil }

func remoteEnableCommand(e env, dir string, args []string) int {
	fs := flag.NewFlagSet("studio remote enable", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	transport := fs.String("transport", remote.TransportNode, "node (Looptender's own tailnet node) or serve (tailscale serve to a loopback port)")
	port := fs.Int("port", remoteDefaultPort, "loopback port for the serve transport")
	var logins remoteLogins
	fs.Var(&logins, "allow-login", "a tailnet login that may reach the sign-in page; repeatable; default: the login that owns the node")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *port < 1024 || *port > 65535 {
		return exitUsage
	}
	if !remotePersonOnly(e) {
		return exitFailed
	}
	st, err := remote.LoadSettings(dir)
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	if st.Transport != *transport && st.Host != "" {
		e.errf("studio remote: the address is already %s on the %s transport; run looptender studio remote forget first to change transport, then pair devices again", st.Host, st.Transport)
		return exitFailed
	}
	st.Enabled, st.Transport, st.ServePort = true, *transport, *port
	if len(logins) > 0 {
		st.AllowedLogins = slices.Compact(slices.Sorted(slices.Values(logins)))
	}
	if err := remote.SaveSettings(dir, st); err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	remote.NewAudit(dir).Append(remote.AuditEntry{Time: time.Now(), Action: "remote-on", Outcome: "done"})
	fmt.Fprintln(e.stdout, "remote access is on. Start it with: looptender studio remote serve")
	return exitOK
}

func remoteOffCommand(e env, dir string, forget bool) int {
	if !remotePersonOnly(e) {
		return exitFailed
	}
	st, err := remote.LoadSettings(dir)
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	st.Enabled = false
	if forget {
		st.Host, st.AllowedLogins = "", nil
	}
	if err := remote.SaveSettings(dir, st); err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	var reply remoteSocketReply
	_ = remoteAsk(e.ctx, dir, remoteSocketRequest{Op: "off"}, &reply)
	action := "remote-off"
	if forget {
		action = "remote-forget"
		for i := 0; i < 50 && remoteAsk(e.ctx, dir, remoteSocketRequest{Op: "status"}, &reply) == nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if err := forgetRemoteNode(e.ctx, dir); err != nil {
			e.errf("studio remote: the node's state could not be removed: %v", err)
			return exitFailed
		}
		d, err := remote.LoadDevices(dir)
		if err == nil {
			now := time.Now().UTC()
			for i := range d.Devices {
				if d.Devices[i].Active() {
					d.Devices[i].RevokedAt = &now
				}
			}
			_ = remote.SaveDevices(dir, d)
		}
	}
	remote.NewAudit(dir).Append(remote.AuditEntry{Time: time.Now(), Action: action, Outcome: "done"})
	if forget {
		fmt.Fprintln(e.stdout, "remote access is off; the tailnet node is signed out and removed, and every paired device is revoked")
	} else {
		fmt.Fprintln(e.stdout, "remote access is off; every remote session has ended")
	}
	return exitOK
}

func remoteDevicesCommand(e env, dir string) int {
	d, err := remote.LoadDevices(dir)
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	n := 0
	for _, x := range d.Devices {
		if !x.Active() {
			continue
		}
		n++
		synced := ""
		if x.Synced {
			synced = ", synced passkey"
		}
		used := "never used"
		if !x.LastUsed.IsZero() {
			used = "last used " + x.LastUsed.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(e.stdout, "%s  %s  paired %s, %s%s\n", x.ID, x.Name, x.PairedAt.UTC().Format(time.RFC3339), used, synced)
	}
	if n == 0 {
		fmt.Fprintln(e.stdout, "no paired devices")
	}
	return exitOK
}

func remoteRevokeCommand(e env, dir string, args []string) int {
	if len(args) != 1 {
		return exitUsage
	}
	var reply remoteSocketReply
	if err := remoteAsk(e.ctx, dir, remoteSocketRequest{Op: "revoke", ID: args[0]}, &reply); err == nil {
		if reply.Error != "" {
			e.errf("studio remote: %s", reply.Error)
			return exitFailed
		}
		fmt.Fprintln(e.stdout, "revoked; its sessions have ended")
		return exitOK
	}
	d, err := remote.LoadDevices(dir)
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	i := slices.IndexFunc(d.Devices, func(x remote.Device) bool { return x.ID == args[0] && x.Active() })
	if i < 0 {
		e.errf("studio remote: no paired device %q", args[0])
		return exitFailed
	}
	now := time.Now().UTC()
	d.Devices[i].RevokedAt = &now
	if err := remote.SaveDevices(dir, d); err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	remote.NewAudit(dir).Append(remote.AuditEntry{Time: now, Action: "device-revoke", Device: d.Devices[i].Name, Key: remote.CredentialKey(d.Devices[i].CredentialID), Outcome: "done"})
	fmt.Fprintln(e.stdout, "revoked")
	return exitOK
}

func remotePairCommand(e env, dir string, args []string, in io.Reader) int {
	fs := flag.NewFlagSet("studio remote pair", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	name := fs.String("name", "", "a name for the device, for example \"Example phone\"")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *name == "" {
		return exitUsage
	}
	if !remotePersonOnly(e) {
		return exitFailed
	}
	var reply remoteSocketReply
	if err := remoteAsk(e.ctx, dir, remoteSocketRequest{Op: "pair-start", Name: *name}, &reply); err != nil {
		e.errf("studio remote: remote access is not being served here; start it with: looptender studio remote serve")
		return exitFailed
	}
	if reply.Error != "" {
		e.errf("studio remote: %s", reply.Error)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "On the device, open this link over your tailnet within five minutes:\n\n  %s\n\n", reply.Link)
	deadline := time.Now().Add(remote.PairingTTL)
	for time.Now().Before(deadline) {
		if err := remoteAsk(e.ctx, dir, remoteSocketRequest{Op: "pair-pending"}, &reply); err != nil || reply.Error != "" {
			e.errf("studio remote: the pairing ended")
			return exitFailed
		}
		if reply.Comparison {
			break
		}
		select {
		case <-e.ctx.Done():
			return exitFailed
		case <-time.After(time.Second):
		}
	}
	if !reply.Comparison {
		e.errf("studio remote: the pairing expired; nothing was added")
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "The device %q created a passkey%s.\nType the code the device shows, then confirm with Touch ID or your password: ", reply.Name, map[bool]string{true: " (synced across its account)", false: ""}[reply.Synced])
	line, _ := bufio.NewReader(in).ReadString('\n')
	if err := remoteAsk(e.ctx, dir, remoteSocketRequest{Op: "pair-approve", Code: strings.TrimSpace(line)}, &reply); err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	if reply.Error != "" {
		e.errf("studio remote: %s; nothing was added", reply.Error)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "paired %q. Sign in on the device at https://%s/sign-in\n", reply.Name, reply.Host)
	return exitOK
}

type remoteSocketRequest struct {
	Op   string `json:"op"`
	Name string `json:"name,omitempty"`
	Code string `json:"code,omitempty"`
	ID   string `json:"id,omitempty"`
}

type remoteSocketReply struct {
	Error      string `json:"error,omitempty"`
	Host       string `json:"host,omitempty"`
	Node       string `json:"node,omitempty"`
	LoginURL   string `json:"login_url,omitempty"`
	Locked     string `json:"locked,omitempty"`
	AuditLost  int    `json:"audit_lost,omitempty"`
	AuditAt    string `json:"audit_at,omitempty"`
	Link       string `json:"link,omitempty"`
	Name       string `json:"name,omitempty"`
	Synced     bool   `json:"synced,omitempty"`
	Comparison bool   `json:"comparison,omitempty"`
}

func remoteAsk(ctx context.Context, dir string, q remoteSocketRequest, reply *remoteSocketReply) error {
	*reply = remoteSocketReply{}
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", filepath.Join(dir, remoteSocketName))
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Minute))
	if err := json.NewEncoder(c).Encode(q); err != nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(c, 64<<10)).Decode(reply)
}

type remoteLive struct {
	mu       sync.Mutex
	svc      *remote.Service
	dir      string
	host     string
	node     nodeStatus
	stop     func()
	presence presenceChecker
	now      func() time.Time
}

func (l *remoteLive) setNode(s nodeStatus) nodeStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	prev := l.node
	l.node = s
	return prev
}

func (l *remoteLive) setHost(h string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.host = h
}

func (l *remoteLive) setService(svc *remote.Service) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.svc = svc
}

func (l *remoteLive) snapshot() (*remote.Service, string, nodeStatus) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.svc, l.host, l.node
}

func (l *remoteLive) answer(ctx context.Context, q remoteSocketRequest) remoteSocketReply {
	svc, host, node := l.snapshot()
	switch q.Op {
	case "status":
		r := remoteSocketReply{Host: host}
		if node.State != "" {
			r.Node, r.LoginURL = node.State, node.AuthURL
		}
		if svc != nil {
			if t := svc.LockedUntil(); t.After(l.now()) {
				r.Locked = t.UTC().Format(time.RFC3339)
			}
			if n, at := svc.AuditFailures(); n > 0 {
				r.AuditLost, r.AuditAt = n, at.Format(time.RFC3339)
			}
		}
		return r
	case "off":
		l.stop()
		return remoteSocketReply{}
	}
	if svc == nil {
		return remoteSocketReply{Error: "the tailnet node is not signed in yet; run looptender studio remote status"}
	}
	switch q.Op {
	case "pair-start":
		code, err := svc.StartPairing(q.Name)
		if err != nil {
			return remoteSocketReply{Error: err.Error()}
		}
		return remoteSocketReply{Link: "https://" + host + "/pair#" + code}
	case "pair-pending":
		p, ok := svc.Pending()
		if !ok {
			return remoteSocketReply{Error: remote.ErrNoPairing.Error()}
		}
		return remoteSocketReply{Name: p.Name, Synced: p.Synced, Comparison: p.Comparison != ""}
	case "pair-approve":
		p, ok := svc.Pending()
		if !ok || p.Comparison == "" {
			return remoteSocketReply{Error: remote.ErrNoPairing.Error()}
		}
		sum := sha256.Sum256([]byte("looptender-remote-pair\n" + p.Name + "\n" + p.Comparison))
		digest := hex.EncodeToString(sum[:])
		reason := "looptender: pair " + cutRunes(p.Name, 64) + " for remote access to Studio"
		d, err := svc.ApprovePairing(q.Code, func() error { return confirmPresenceFor(ctx, l.presence, digest, reason, l.now) })
		if err != nil {
			return remoteSocketReply{Error: err.Error()}
		}
		return remoteSocketReply{Name: d.Name, Host: host}
	case "revoke":
		if err := svc.Revoke(q.ID, remote.Peer{Login: "local terminal"}); err != nil {
			return remoteSocketReply{Error: err.Error()}
		}
		return remoteSocketReply{}
	}
	return remoteSocketReply{Error: "unknown request"}
}

func serveRemoteSocket(ctx context.Context, dir string, live *remoteLive) (func(), error) {
	path := filepath.Join(dir, remoteSocketName)
	_ = os.Remove(path)
	ln, info, err := panelListenPrivate(path)
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(3 * time.Minute))
				var q remoteSocketRequest
				if json.NewDecoder(io.LimitReader(c, 4<<10)).Decode(&q) != nil {
					return
				}
				_ = json.NewEncoder(c).Encode(live.answer(ctx, q))
			}()
		}
	}()
	return func() {
		_ = ln.Close()
		if now, err := os.Lstat(path); err == nil && os.SameFile(info, now) {
			_ = os.Remove(path)
		}
	}, nil
}

func remoteServeCommand(e env, dir string, args []string) int {
	fs := flag.NewFlagSet("studio remote serve", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	registryFlag := fs.String("directory", "", "loop registry directory")
	keyStdin := fs.Bool("auth-key-stdin", false, "read a tailnet auth key from standard input for the node's first sign-in; it is not stored by Looptender")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return exitUsage
	}
	if !remotePersonOnly(e) {
		return exitFailed
	}
	st, err := remote.LoadSettings(dir)
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	if !st.Enabled {
		e.errf("studio remote: remote access is off; turn it on with: looptender studio remote enable")
		return exitFailed
	}
	if err := remoteListServable(dir, remoteServeCanPair()); err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	registryDir, err := registryDirectory(*registryFlag)
	if err != nil {
		return exitUsage
	}
	authKey := ""
	if *keyStdin {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, 512))
		authKey = strings.TrimSpace(string(b))
	}
	ctx, cancel := signal.NotifyContext(e.ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	live := &remoteLive{dir: dir, stop: cancel, presence: localPresence, now: time.Now}
	closeSocket, err := serveRemoteSocket(ctx, dir, live)
	if err != nil {
		e.errf("studio remote: the local control socket could not open: %v", err)
		return exitFailed
	}
	defer closeSocket()
	var t remoteTransport
	switch st.Transport {
	case remote.TransportServe:
		t, err = remoteStartServe(ctx, remotePortOf(st), remoteTailscaleCLI)
	default:
		t, err = remoteStartNode(ctx, dir, authKey, func(s nodeStatus) {
			prev := live.setNode(s)
			if s.AuthURL != "" && prev.AuthURL != s.AuthURL {
				fmt.Fprintf(e.stdout, "sign the node in to your tailnet: %s\n", s.AuthURL)
			}
		})
	}
	authKey = ""
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	defer t.Close()
	host := t.Host()
	live.setHost(host)
	if st.Host != "" && !strings.EqualFold(st.Host, host) {
		e.errf("studio remote: this address is now %s but devices were paired for %s; run looptender studio remote forget and pair them again", host, st.Host)
		return exitFailed
	}
	if st.Host == "" {
		st.Host = host
		if len(st.AllowedLogins) == 0 {
			if owner := remoteOwnerLogin(ctx, t); owner != "" {
				st.AllowedLogins = []string{owner}
			}
		}
		if err := remote.SaveSettings(dir, st); err != nil {
			e.errf("studio remote: %v", err)
			return exitFailed
		}
	}
	if len(st.AllowedLogins) == 0 {
		e.errf("studio remote: no tailnet login is allowed; enable again with --allow-login")
		return exitFailed
	}
	svc, err := remote.New(remote.Options{Dir: dir, Settings: st, CanPair: remoteServeCanPair()})
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	defer svc.CloseAudit()
	live.setService(svc)
	reader := &dockReader{ctx: ctx, directory: registryDir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, versions: true, accountsDir: panelAccountsDir}
	if pd, err := panelDirectory(""); err == nil {
		reader.panelDir = pd
	}
	rs, err := newRemoteServer(ctx, svc, t, registryDir, reader, dockDefaultRefresh, time.Now)
	if err != nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	defer rs.studio.close()
	srv := &http.Server{Handler: rs, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	go func() {
		<-ctx.Done()
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		_ = srv.Shutdown(sctx)
	}()
	fmt.Fprintf(e.stdout, "remote Studio: https://%s/ (allowed: %s)\n", host, strings.Join(st.AllowedLogins, ", "))
	if st.Transport == remote.TransportServe {
		fmt.Fprintf(e.stdout, "if not done yet, run: tailscale serve --bg --https=443 http://127.0.0.1:%d\n", remotePortOf(st))
	}
	if err := srv.Serve(t.Listener()); err != nil && !errors.Is(err, http.ErrServerClosed) && ctx.Err() == nil {
		e.errf("studio remote: %v", err)
		return exitFailed
	}
	svc.EndAllSessions()
	return exitOK
}

func remoteOwnerLogin(ctx context.Context, t remoteTransport) string {
	switch v := t.(type) {
	case *nodeTransport:
		st, err := v.lc.Status(ctx)
		if err != nil || st.Self == nil {
			return ""
		}
		if u, ok := st.User[st.Self.UserID]; ok {
			return u.LoginName
		}
	case *serveTransport:
		return detectTailscale(ctx, v.tsRun).Login
	}
	return ""
}

var (
	remoteStartNode    = startRemoteNode
	remoteStartServe   = startServeTransport
	remoteServeCanPair = remoteCanPair
)

func remoteListServable(dir string, canPair bool) error {
	d, err := remote.LoadDevices(dir)
	if err != nil {
		return err
	}
	if err := remote.CheckPairable(d, canPair); err != nil {
		return fmt.Errorf("%w; run the macOS build with the presence helper that paired them, or revoke each with looptender studio remote revoke <id> (listed by looptender studio remote devices), or run looptender studio remote forget", err)
	}
	return nil
}
