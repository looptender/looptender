package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

//go:embed dockui/index.html dockui/dock.css dockui/dock.js dockui/expired.js dockui/routes-help.html
var dockUI embed.FS

const (
	dockDefaultRefresh = 15 * time.Second
	dockMinRefresh     = 5 * time.Second
	dockMaxRefresh     = 10 * time.Minute
	dockMaxResponse    = 8 << 20
	dockReadTimeout    = 20 * time.Second
	dockReadParallel   = 4
	dockAPIPath        = "api/v1/dock"
	dockMaxDeliveries  = 64
	dockServerPath     = "api/v1/server"
)

const dockRetired = "dock: the dock page is retired where looptender panel runs. looptender panel opens Looptender Studio (--read-only for a page that cannot change anything)."

func dockCommand(e env, args []string) int {
	if panelSupported() {
		e.errf("%s", dockRetired)
		return exitUsage
	}
	fs := flag.NewFlagSet("dock", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	directory := fs.String("directory", "", "private registry directory")
	port := fs.Int("port", 0, "loopback port to listen on; 0 picks a free one")
	refresh := fs.Duration("refresh", dockDefaultRefresh, "how often the page reads again (5s to 10m)")
	staleAfter := fs.Duration("stale-after", defaultStaleAfter, "age at which a check or child listing is shown as stale")
	offline := fs.Bool("offline", false, "read saved evidence without daemon or quota provider queries")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, "Usage: looptender dock [--port N] [--refresh 15s] [--stale-after 30m] [--directory private-registry] [--offline]")
			fmt.Fprintln(e.stdout, "Serve a read-only page about every registered loop on 127.0.0.1 until interrupted, on Windows, where looptender panel and Studio do not run yet. Supervision is not affected.")
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("dock: invalid arguments; see dock --help")
		return exitUsage
	}
	if fs.NArg() != 0 || *port < 0 || *port > 65535 || *refresh < dockMinRefresh || *refresh > dockMaxRefresh || *staleAfter <= 0 {
		e.errf("dock: port 0-65535, refresh 5s-10m, a positive stale-after; no positional arguments")
		return exitUsage
	}
	if _, err := registryDirectory(*directory); err != nil {
		e.errf("dock: registry directory unavailable")
		return exitUsage
	}
	ln, err := dockListen(*port)
	if err != nil {
		e.errf("dock: cannot listen on 127.0.0.1:%d", *port)
		return exitFailed
	}
	token, err := dockNewToken()
	if err != nil {
		ln.Close()
		e.errf("dock: no random source for the access token")
		return exitFailed
	}
	reader := &dockReader{ctx: e.ctx, directory: *directory, refresh: *refresh, staleAfter: *staleAfter, query: inspectDaemon, versions: true, routerOffline: *offline}
	if *offline {
		reader.query = func(ctx context.Context, dir, current string, _ bool) daemonStatus {
			return inspectDaemon(ctx, dir, current, true)
		}
	}
	srv := newDockServer(ln.Addr().(*net.TCPAddr).Port, dockTokenAuth{token: token}, reader)
	fmt.Fprintf(e.stdout, "The looptender panel is being served, read-only, for this computer only:\n\n  %s\n\nPress Ctrl-C to stop it. Stopping the page leaves supervision running.\n", srv.url(token))
	stopUsage := startAccountUsageScheduler(e.ctx, reader.accountsDir, *offline)
	defer stopUsage()
	return srv.serve(e.ctx, ln, e.stderr)
}

func dockListen(port int) (net.Listener, error) {
	return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

func dockNewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type dockAuth interface {
	authorize(r *http.Request) (resource string, ok bool)
}

type dockTokenAuth struct{ token string }

func (a dockTokenAuth) authorize(r *http.Request) (string, bool) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	seg, rest, found := strings.Cut(p, "/")
	if !found || a.token == "" || len(seg) != len(a.token) || subtle.ConstantTimeCompare([]byte(seg), []byte(a.token)) != 1 {
		return "", false
	}
	return rest, true
}

type dockGuard struct{ hosts map[string]bool }

func newDockGuard(port int) dockGuard {
	p := strconv.Itoa(port)
	return dockGuard{hosts: map[string]bool{"127.0.0.1:" + p: true, "localhost:" + p: true}}
}

func (g dockGuard) allow(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if !g.hosts[strings.ToLower(r.Host)] {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		host, ok := strings.CutPrefix(strings.ToLower(o), "http://")
		if !ok || !g.hosts[host] {
			return false
		}
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	return true
}

type dockServer struct {
	prDeliveryGate sync.Mutex
	prDeliveryOps  *dockPRDeliveryOps

	port   int
	guard  dockGuard
	auth   dockAuth
	reader *dockReader
	served dockServed
}

type dockServed struct {
	EmbeddedStudio          bool       `json:"embeddedStudio,omitempty"`
	AccountUsageUpdating    bool       `json:"accountUsageUpdating,omitempty"`
	SchemaVersion           int        `json:"schemaVersion"`
	ServedBy                string     `json:"servedBy"`
	IdleSeconds             int        `json:"idleSeconds,omitempty"`
	Version                 string     `json:"version"`
	VersionText             string     `json:"versionText"`
	Changes                 string     `json:"changes,omitempty"`
	ChangesSince            *time.Time `json:"changesSince,omitempty"`
	ChangesText             dockText   `json:"changesText,omitempty"`
	Form                    string     `json:"form,omitempty"`
	NotifyForm              string     `json:"notifyForm,omitempty"`
	RouteChanges            string     `json:"routeChanges,omitempty"`
	AccountQuotaProviders   []string   `json:"accountQuotaProviders,omitempty"`
	AccountQuota            bool       `json:"accountQuota,omitempty"`
	AccountCheck            bool       `json:"accountCheck,omitempty"`
	AccountConnectProviders []string   `json:"accountConnectProviders,omitempty"`
	AccountRemove           bool       `json:"accountRemove,omitempty"`
	SendAllowanceEdit       bool       `json:"sendAllowanceEdit,omitempty"`
	AccountSelectionReview  bool       `json:"accountSelectionReview,omitempty"`
	AccountOrder            bool       `json:"accountOrder,omitempty"`
	HandoffApprovals        bool       `json:"handoffApprovals,omitempty"`
	PersonActions           bool       `json:"personActions,omitempty"`
	LocalEnrollApprovals    bool       `json:"localEnrollApprovals,omitempty"`
	PresenceCheck           bool       `json:"presenceCheck,omitempty"`
	Timing                  string     `json:"timing,omitempty"`
}

func newDockServer(port int, auth dockAuth, reader *dockReader) *dockServer {
	return &dockServer{port: port, guard: newDockGuard(port), auth: auth, reader: reader, served: dockServed{SchemaVersion: 1, ServedBy: "dock",
		Version: dockBuildLabel(version), VersionText: dockPanelVersionText(version),
		ChangesText: txt("Read-only: this page cannot change loops or accounts. Separately authorized automatic usage reads may still run.")}}
}

func (s *dockServer) url(token string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/%s/", s.port, token)
}

func (s *dockServer) serve(ctx context.Context, ln net.Listener, stderr io.Writer) int {
	return dockServeHandler(ctx, ln, s, stderr)
}

func dockServeHandler(ctx context.Context, ln net.Listener, h http.Handler, stderr io.Writer) int {
	hs := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: dockReadTimeout + 10*time.Second,
		IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: nil}
	done := make(chan error, 1)
	go func() { done <- hs.Serve(ln) }()
	select {
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = hs.Shutdown(shut)
		<-done
		return exitOK
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return exitOK
		}
		fmt.Fprintln(stderr, "dock: the page stopped being served unexpectedly")
		return exitFailed
	}
}

func dockSecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
}

func (s *dockServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	dockSecurityHeaders(w.Header())
	if r.Method == http.MethodPost {
		if !dockAllowReadOnlyPost(r, s.port) {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		resource, ok := s.auth.authorize(r)
		if !ok {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		if isRoutePlanPath(resource) {
			s.serveRoutePlan(w, r)
			return
		}
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	if !s.guard.allow(r) {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	resource, ok := s.auth.authorize(r)
	if !ok {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	switch resource {
	case "":
		s.asset(w, "dockui/index.html", "text/html; charset=utf-8")
	case "dock.css":
		s.asset(w, "dockui/dock.css", "text/css; charset=utf-8")
	case "routes-help.html":
		s.asset(w, "dockui/routes-help.html", "text/html; charset=utf-8")
	case "dock.js":
		s.asset(w, "dockui/dock.js", "text/javascript; charset=utf-8")
	case dockServerPath:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.served)
	case dockPRDeliveryPath:
		s.servePRDelivery(w, r)
	case dockRoutePlanPath, dockRoutePlanV1Path:
		s.serveRoutePlan(w, r)
	case dockAccountsPath:
		body, err := s.reader.accountsJSON(r.URL.Query().Get("reference"))
		if err != nil {
			http.Error(w, "saved accounts changed or expired; read the panel again", http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	case dockAPIPath, dockUsagePath:
		identifiers := r.URL.Query().Get("identifiers") == "1"
		var body []byte
		var err error
		if resource == dockUsagePath {
			body, err = s.reader.usageJSON()
		} else {
			body, err = s.reader.json(identifiers)
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	default:
		http.NotFound(w, r)
	}
}

func (s *dockServer) asset(w http.ResponseWriter, name, contentType string) {
	b, err := dockUI.ReadFile(name)
	if err != nil {
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(b)
}

type dockReader struct {
	deliveryReader func(*config.Config, time.Time) *deliveryView

	accountsDir string
	environ     []string
	builds      *buildSession
	ctx         context.Context
	directory   string
	refresh     time.Duration
	staleAfter  time.Duration
	query       clientDaemonQuery
	now         func() time.Time
	timeout     time.Duration

	hostOnce sync.Once
	host     string

	mu            sync.Mutex
	cache         map[bool]dockCached
	accountsMu    sync.Mutex
	accountBodies map[bool]dockAccountCached

	versions      bool
	panelDir      string
	routerDir     string
	routerOffline bool
	askBB         bool
	services      dockServiceFiles
}

type dockCached struct {
	at    time.Time
	body  []byte
	usage []byte
}

func (d *dockReader) hostname() string {
	d.hostOnce.Do(func() { d.host, _ = os.Hostname() })
	return d.host
}

func (d *dockReader) clock() time.Time {
	if d.now != nil {
		return d.now().UTC()
	}
	return time.Now().UTC()
}

func (d *dockReader) json(identifiers bool) ([]byte, error) {
	c, err := d.bodies(identifiers)
	return c.body, err
}

func (d *dockReader) usageJSON() ([]byte, error) {
	d.mu.Lock()
	for _, identifiers := range []bool{false, true} {
		if c, ok := d.cache[identifiers]; ok && c.usage != nil && time.Since(c.at) < 2*time.Second {
			d.mu.Unlock()
			return c.usage, nil
		}
	}
	d.mu.Unlock()
	c, err := d.bodies(false)
	return c.usage, err
}

func (d *dockReader) bodies(identifiers bool) (dockCached, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[identifiers]; ok && time.Since(c.at) < 2*time.Second {
		return c, nil
	}
	base := d.ctx
	if base == nil {
		base = context.Background()
	}
	timeout := d.timeout
	if timeout == 0 {
		timeout = dockReadTimeout
	}
	ctx, cancel := context.WithTimeout(base, timeout)
	defer cancel()
	report := d.read(ctx, identifiers)
	if base.Err() != nil {
		return dockCached{}, base.Err()
	}
	reference, err := panelRandom(16)
	if err != nil {
		return dockCached{}, err
	}
	web, accountBody, err := dockSplitAccounts(report, reference)
	if err != nil {
		return dockCached{}, err
	}
	var buf, usage bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(web); err != nil {
		return dockCached{}, err
	}
	if buf.Len() > dockMaxResponse {
		return dockCached{}, errors.New("dock report exceeds its bound")
	}
	if err := json.NewEncoder(&usage).Encode(report.usage); err != nil {
		return dockCached{}, err
	}
	if usage.Len() > dockMaxUsageResponse {
		return dockCached{}, errors.New("usage page exceeds its bound")
	}
	out := dockCached{at: time.Now(), body: buf.Bytes(), usage: usage.Bytes()}
	d.accountsMu.Lock()
	if d.accountBodies == nil {
		d.accountBodies = map[bool]dockAccountCached{}
	}
	d.accountBodies[identifiers] = dockAccountCached{at: out.at, reference: reference, body: accountBody}
	d.accountsMu.Unlock()
	if report.Complete {
		if d.cache == nil {
			d.cache = map[bool]dockCached{}
		}
		d.cache[identifiers] = out
	}
	return out, nil
}

func (d *dockReader) read(ctx context.Context, identifiers bool) (result dockReport) {
	var useLoops []accountUseLoop
	defer func() {
		view := accounts.View{State: "unavailable", Complete: false, Cards: []accounts.Card{}}
		var catalog *accounts.File
		var qViews map[string]accounts.QuotaView
		var logins map[string]accounts.LoginEntry
		var pollingGranted map[string]bool
		if dir, err := accountsDirectory(d.accountsDir); err == nil && ctx.Err() == nil {
			if f, err := accounts.Load(dir); err == nil {
				view, catalog = accounts.Project(f, d.clock()), &f
				qViews = accounts.QuotaViews(dir, f, os.Environ(), d.clock())
				accounts.OverlayRouterReadings(qViews, f, routerLiveNow(ctx, d.clock()).readings, d.clock())
				accounts.AttachQuota(&view, qViews)
				attachAccountUsageUpdating(&view, dir, os.Environ(), d.clock())
				if loadedLogins, err := accounts.LoadLogins(dir); err == nil {
					logins = loadedLogins
					accounts.AttachLogins(&view, logins)
				}
				pollingGranted = loadPollingGrantedMap(dir)
				attachLocalAccountStatus(&view, f, os.Environ(), d.clock())
				accounts.AttachProgramPresence(&view, f)
				for i, e := range f.Entries {
					if i < len(view.Cards) && view.Cards[i].ID == e.ID && !accountContextExists(e) {
						view.Cards[i].ContextMissing = true
					}
				}
				if order, err := accounts.LoadOrder(dir); err == nil {
					ordered := accounts.Ordered(f, order)
					accounts.SortCards(&view, ordered)
					handles := make([]string, 0, len(ordered))
					for _, id := range ordered {
						if h := f.Handle(id); h != "" {
							handles = append(handles, h)
						}
					}
					result.accountOrder = handles
				}
				if routing, err := accounts.LoadRouting(dir); err == nil {
					result.accountDefaultRouteOrder = routing.DefaultRouteOrder
				}
				result.accountDefaultRoutes, result.accountDefaultRoutesDiffer = studioDefaultRoutesOf(f, d.accountsDir)
				if reserves, err := accounts.LoadReserves(dir); err == nil {
					byHandle := make(map[string]int, len(reserves.Reserves))
					for id, pct := range reserves.Reserves {
						if h := f.Handle(id); h != "" {
							byHandle[h] = pct
						}
					}
					result.accountReserves = byHandle
				}
				canReauth := make(map[string]bool, len(f.Entries))
				env := d.environ
				if env == nil {
					env = os.Environ()
				}
				if accountConnectEnvironmentAllowed(env) {
					reauthCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					for _, e := range f.Entries {
						if h := f.Handle(e.ID); h != "" && accountReauthEligible(reauthCtx, dir, e.ID, env) {
							canReauth[h] = true
						}
					}
					cancel()
				}
				result.accountCanReauth = canReauth
				updating := make(map[string]dockAccountUpdating, len(view.Cards))
				for _, card := range view.Cards {
					if h := f.Handle(card.ID); h != "" {
						updating[h] = dockAccountUpdating{updating: card.UsageUpdating, status: card.Status}
					}
				}
				result.accountUpdating = updating
				loginViews := make(map[string]*accounts.LoginView, len(view.Cards))
				for _, card := range view.Cards {
					if h := f.Handle(card.ID); h != "" && card.Login != nil {
						loginViews[h] = card.Login
					}
				}
				result.accountLogins = loginViews
				checks := map[string]*studioSignInCheck{}
				for _, e := range f.Entries {
					if h := f.Handle(e.ID); h != "" {
						if found := accountSignInCheck(e, logins, d.clock()); found != nil {
							checks[h] = found
						}
					}
				}
				result.accountSignInChecks = checks
				launcherCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				result.claudeLauncher = studioClaudeLauncherOffer(launcherCtx, env)
				cancel()
			}
		}
		dockLinkAccountRoutes(&view, result)
		result.Accounts = &view
		result.AccountUses, result.AccountUsesOmitted = dockAccountUses(result, view, catalog, identifiers, d.clock())
		if catalog != nil {
			sum := summarizeAccountUse(ctx, *catalog, useLoops, accountuse.QuotaCache{Views: qViews, Logins: logins, PollingGranted: pollingGranted}, d.askBB && !d.routerOffline, false, d.clock())
			result.AccountUse = sum.Accounts
			result.accountUnknown = sum.UnknownLoops
			result.accountLoopsRead = ctx.Err() == nil
		}
		result.SharedAccountNeeds = dockSharedAccountWarnings(result.AccountUse)
		result.RouteLadder = dockStandardRouteLadder(d.directory, catalog, view, qViews, logins, d.clock())
	}()

	now := d.clock()
	dir, err := registryDirectory(d.directory)
	if err != nil {
		return buildDockReport(nil, now, d.refresh, d.staleAfter, identifiers, false, 0, true)
	}
	f, err := registry.Load(dir)
	if err != nil {
		return buildDockReport(nil, now, d.refresh, d.staleAfter, identifiers, false, 0, true)
	}
	entries := f.Entries
	omitted := 0
	if len(entries) > dockMaxLoops {
		omitted, entries = len(entries)-dockMaxLoops, entries[:dockMaxLoops]
	}
	each := func(fn func(i int)) {
		sem := make(chan struct{}, dockReadParallel)
		var wg sync.WaitGroup
		for i := range f.Entries {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				fn(i)
			}(i)
		}
		wg.Wait()
	}
	loaded := make([]*config.Config, len(f.Entries))
	each(func(i int) {
		if cfg, ok := clientConfig(f.Entries[i]); ok && ctx.Err() == nil {
			loaded[i] = cfg
		}
	})
	validated := make(map[string]*config.Config, len(f.Entries))
	for i, entry := range f.Entries {
		validated[entry.ID] = loaded[i]
	}
	inputs := make([]dockInput, len(entries))
	catalog := routeAccountCatalog(d.accountsDir)
	var logins map[string]accounts.LoginEntry
	if adir, err := accountsDirectory(d.accountsDir); err == nil && catalog != nil {
		logins, _ = accounts.LoadLogins(adir)
	}
	each(func(i int) {
		if i < len(entries) {
			inputs[i] = d.readLoop(ctx, dir, entries[i], f.Entries, validated, now)
			if inputs[i].Chain != nil {
				inputs[i].Chain.Catalog, inputs[i].Chain.Logins = catalog, logins
				inputs[i].Chain.RouteAccount, inputs[i].Chain.RouteAccountErr = state.LoadRouteAccount(entries[i].StateDir)
			}
		}
	})
	for i, entry := range entries {
		var h *health.Registry
		if inputs[i].Chain != nil {
			h = inputs[i].Chain.Health
		}
		if l, ok := accountUseLoopOf(ctx, entry, validated[entry.ID], h); ok {
			useLoops = append(useLoops, l)
		}
	}
	r := buildDockReport(inputs, now, d.refresh, d.staleAfter, identifiers, true, omitted, ctx.Err() == nil)
	r.LaneDisk = projectDockLaneDisk(loadPendingHandoffRequests(panelClientsDir(d.panelDir), now))
	if lreqs := projectDockLocalEnrollRequests(f.Entries); len(lreqs) > 0 {
		r.LocalEnrollRequests = lreqs
		r.AllClear = false
	}
	if hreqs := projectDockHandoffRequests(panelClientsDir(d.panelDir), f.Entries, identifiers, now); len(hreqs) > 0 {
		r.HandoffRequests = hreqs
		r.AllClear = false
		if len(r.NeedsYou) == 0 {
			if len(hreqs) == 1 {
				r.NeedsLine = "1 handoff approval waiting"
			} else {
				r.NeedsLine = fmt.Sprintf("%d handoff approvals waiting", len(hreqs))
			}
		}
	}
	r.Notify = readNotifyState(panelClientsDir(d.panelDir), now)
	h := readHost(ctx)
	r.Host = &h
	if rs, ok := readRouterSummary(ctx, d.routerDir, d.routerOffline); ok {
		r.Router = &rs
		r.Notices = append(routerNotices(r.Router), r.Notices...)
	}
	r.routerSwitching = routerSwitchingSummary(ctx, d.routerDir, d.accountsDir)
	tgState := awayTelegramNotices()
	r.telegramNotices = telegramHostNotices(tgState, now)
	if tgState.State == telegram.NoticesNotSetUp {
		byKey := make(map[string]*config.Config, len(validated))
		for id, cfg := range validated {
			byKey[dockKey(id)] = cfg
		}
		r.telegramNotices = telegramLoopNotices(r.Loops, byKey, now)
	}
	if n := append(hostNotices(&h, now), r.telegramNotices...); len(n) > 0 {
		r.Notices = append(n, r.Notices...)
	}
	if d.versions {
		var clients *clientsFile
		var clientsErr error
		if dir := panelClientsDir(d.panelDir); dir != "" {
			clients, clientsErr = loadClients(dir)
		}
		v := dockVersionsOf(r.Loops, clients, clientsErr, now)
		r.Versions = &v
	}
	return r
}

func (d *dockReader) readLoop(ctx context.Context, dir string, entry registry.Entry, all []registry.Entry, validated map[string]*config.Config, now time.Time) dockInput {
	in := dockInput{Entry: entry, Hostname: d.hostname()}
	if ctx.Err() != nil {
		in.Client = clientStatusReport{SchemaVersion: 1, RegistrationID: entry.ID, ReadAt: now, Outcome: "unavailable", Issues: []string{"cancelled"}}
		return in
	}
	var daemon daemonStatus
	query := func(ctx context.Context, stateDir, current string, offline bool) daemonStatus {
		daemon = d.query(ctx, stateDir, current, offline)
		return daemon
	}
	in.Client = readClientStatus(ctx, dir, entry.ID, false, false, d.staleAfter, now, query)
	in.Daemon = daemon
	if rec, err := loadAdoptRecord(entry.StateDir); err == nil {
		in.AdoptRecord = rec
	}
	in.FreshService = freshServiceOf(entry.StateDir)
	if in.Client.Snapshot == nil && d.query != nil && ctx.Err() == nil && slices.Contains(in.Client.Issues, "binding_unavailable") {
		in.Daemon = d.query(ctx, entry.StateDir, version, false)
	}
	if d.versions {
		in.ServiceFile = d.services.compare(ctx, entry.StateDir)
		bc, _ := d.builds.assess(entry, daemon, now)
		in.BuildChange = &bc
	}
	in.Move = studioLoopMoveOf(validated[entry.ID], now)
	if f, exists, err := nativelane.Load(entry.StateDir); exists && err == nil {
		in.NativeLanes = f.Lanes
	} else if err != nil {
		in.NativeLanesUnread = true
	}
	if in.Client.Snapshot == nil {
		return in
	}
	if cfg := validated[entry.ID]; cfg != nil {
		in.Repositories = studioLoopReposOf(cfg)
		if cfg.Loop.PRBacklog != nil {
			in.RepoSlug = strings.TrimSpace(cfg.Loop.PRBacklog.Repo)
		}
		in.Chain = &dockChainInput{Primary: cfg.Loop.PrimaryCandidate(), Standard: cfg.Loop.FollowsStandard(), FailoverOn: cfg.Loop.Errors.FailoverOn, SwitchBack: cfg.Loop.SwitchBack.Enabled, TimingOn: cfg.Loop.TimingActive()}
		if cfg.Loop.Timing != nil {
			in.Chain.TimingSteps = cfg.Loop.Timing.Steps
		}
		if fb := currentRoutes(cfg); fb != nil {
			in.Chain.Candidates = fb.Candidates
			if !fb.Probe.Disabled {
				in.Chain.ProbeEvery = fb.Probe.Every.Duration
			}
			if reg, err := health.Load(cfg.Loop.StateDir); err == nil {
				in.Chain.Health = reg
				out := summarize(cfg, reg, now)
				in.Chain.Summary = &out
				in.Chain.Due = map[string]string{}
				for _, c := range fb.Candidates {
					_, in.Chain.Due[c.ID] = reg.Due(c, fb.Probe, now)
				}
				use := usageOf(reg, cfg.Loop.PrimaryCandidate(), now, projectionRules(fb))
				in.Chain.PrimaryUse = &use
			}
		}
		in.AtLimit = atLimitFactsOf(cfg, in.Chain.Health, in.Client.Snapshot.Controls, now)
		reuse := func(context.Context, string, string, bool) daemonStatus { return daemon }
		if out, err := readStatusWithOptions(ctx, cfg, now, d.staleAfter, reuse, statusReadOptions{skipDelivery: true, deliveryReader: d.deliveryReader}); err == nil {
			in.Status = &out
		}
		in.Cortex = dockCortexOf(cfg, d.accountsDir)
		if cfg.Loop.Timing != nil {
			reg := in.Chain.Health
			if reg == nil {
				reg, _ = health.Load(cfg.Loop.StateDir)
			}
			var sw config.TimingSwitch
			swErr := error(config.ErrTimingSwitchUnreadable)
			if path, err := config.TimingSwitchPath(); err == nil {
				sw, swErr = config.LoadTimingSwitch(path)
			}
			in.Timing = dockTimingOf(cfg, reg, sw, swErr, now)
		}
	}
	if ctl, err := control.Load(entry.StateDir); err == nil {
		in.Start = coordinatorStartOf(entry.Loop, entry.StateDir, ctl, now)
	}
	tl := readTimeline(entry.StateDir, now, d.staleAfter, incident.MaxRecords+dockMaxDeliveries, timelineFilter{})
	in.Timeline = &tl
	if c := in.Client.Snapshot.Controls; c != nil && c.AwaitingUser {
		in.Hold = dockHoldFromTimeline(in.Timeline)
	}
	if titles, err := state.LoadLaneTitles(entry.StateDir); err == nil {
		in.LaneTitles = titles
	}
	loop, _, _ := readRegisteredRunsWith(entry, all, true, runsMaxLimit, 0, d.staleAfter, validated)
	in.Runs, in.RunsKnown = loop, loop.Binding == recordAvailable
	return in
}
