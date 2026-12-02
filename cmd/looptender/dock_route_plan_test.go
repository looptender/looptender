package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/routeplan"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

// isolateRoutePlanEnv isolates every userdir, routes, accounts, and registry
// path across macOS, Linux, and Windows so tests never touch live user files.
func isolateRoutePlanEnv(t *testing.T) (root, routesFile, accountsDir, regDir string) {
	t.Helper()
	var err error
	root, err = filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	xdgConfig := filepath.Join(root, "xdg-config")
	xdgState := filepath.Join(root, "xdg-state")
	xdgData := filepath.Join(root, "xdg-data")
	appData := filepath.Join(root, "appdata")
	localAppData := filepath.Join(root, "local-appdata")
	routesFile = filepath.Join(root, "private-config", "routes.yaml")
	accountsDir = filepath.Join(root, "private-accounts")
	regDir = filepath.Join(root, "private-registry")
	for _, d := range []string{home, xdgConfig, xdgState, xdgData, appData, localAppData, filepath.Dir(routesFile), accountsDir, regDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)
	t.Setenv("XDG_STATE_HOME", xdgState)
	t.Setenv("XDG_DATA_HOME", xdgData)
	t.Setenv("APPDATA", appData)
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("LOOPTENDER_ROUTES_FILE", routesFile)
	t.Setenv("KEEPGOING_ROUTES_FILE", "")
	t.Setenv("LOOPTENDER_ACCOUNTS_DIR", accountsDir)
	t.Setenv("KEEPGOING_ACCOUNTS_DIR", "")
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	t.Setenv("KEEPGOING_REGISTRY_DIR", "")

	cfgHome, err := userdir.Config()
	if err != nil || !pathWithin(root, cfgHome) {
		t.Fatalf("userdir.Config escaped root: %q %v", cfgHome, err)
	}
	stHome, err := userdir.State()
	if err != nil || !pathWithin(root, stHome) {
		t.Fatalf("userdir.State escaped root: %q %v", stHome, err)
	}
	return root, routesFile, accountsDir, regDir
}

type routePlanTestFixture struct {
	root        string
	routesFile  string
	accountsDir string
	regDir      string
	now         time.Time
	acct1       accounts.Entry
	acct2       accounts.Entry
	acct1Dir    string
	acct2Dir    string
	stdLoopKey  string
	ownLoopKey  string
	reader      *dockReader
	server      *dockServer
	token       string
}

func newRoutePlanTestFixture(t *testing.T) *routePlanTestFixture {
	t.Helper()
	root, routesFile, accountsDir, regDir := isolateRoutePlanEnv(t)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	acct1Dir := filepath.Join(root, "secret-acct-dir", "alice@example.com-claude")
	acct2Dir := filepath.Join(root, "secret-acct-dir", "bob@example.com-codex")
	for _, d := range []string{acct1Dir, acct2Dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fixtureCLI := filepath.Join(root, "fixture-cli")
	if err := os.WriteFile(fixtureCLI, []byte("fictional stand-in\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	var acct1, acct2 accounts.Entry
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		e1 := accounts.NewEntry(*f, accounts.Entry{
			Label:     "Personal Claude",
			Provider:  "claude-code",
			Mode:      "explicit_directory",
			Directory: acct1Dir,
			CLI:       fixtureCLI,
			Workdir:   root,
		}, "", now, os.Environ())
		f.Entries = append(f.Entries, e1)
		e2 := accounts.NewEntry(*f, accounts.Entry{
			Label:     "Codex Plus",
			Provider:  "codex",
			Mode:      "explicit_directory",
			Directory: acct2Dir,
			CLI:       fixtureCLI,
			Workdir:   root,
		}, "", now, os.Environ())
		f.Entries = append(f.Entries, e2)
		acct1, acct2 = e1, e2
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Write standard routes.yaml linking to acct1 and acct2.
	routesYAML := `version: 1
routes:
  - id: claude-opus
    provider: claude-code
    model: claude-opus-4
    effort: high
    group: claude-main
    account: ` + acct1.ID + `
    enter: same_conversation
  - id: codex-high
    provider: codex
    model: gpt-5-codex
    effort: high
    group: codex-plus
    account: ` + acct2.ID + `
    enter: new_conversation
  - id: claude-headless
    provider: claude-code
    model: claude-sonnet-4
    effort: medium
    group: claude-work
    account_dir: ` + acct1Dir + `
    enter: headless
`
	if err := os.WriteFile(routesFile, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// Create two registered loops: one following standard routes, one with a custom fallbacks file.
	projectDir := filepath.Join(root, "example-project")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Loop 1: follows standard routes, with confirmed probes in health.json.
	stdLoopDir := filepath.Join(root, "loops", "alpha")
	stdStateDir := filepath.Join(stdLoopDir, "state")
	if err := os.MkdirAll(stdStateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stdCfgPath := filepath.Join(stdLoopDir, "looptender.yaml")
	stdCfg := `version: 1
loop:
  name: example-alpha
  state_dir: ` + stdStateDir + `
  adapter: bb
  provider: claude-code
  account: ` + acct1.ID + `
  group: claude-main
  routes: standard
  routes_allow:
    - new_conversation
  prompt: Continue fictional task.
  bb:
    thread: thr_example_alpha
    model: claude-opus-4
    cli: ` + fixtureCLI + `
`
	if err := os.WriteFile(stdCfgPath, []byte(stdCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(stdCfgPath); err != nil {
		t.Fatalf("load stdCfg: %v", err)
	}
	if err := control.Save(stdStateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(stdStateDir, state.File{
		CheckedAt:         now.Add(-2 * time.Minute),
		LastState:         "active",
		ActiveTarget:      state.Primary,
		NewThreadsCreated: 1,
	}); err != nil {
		t.Fatal(err)
	}
	stdHealth := &health.Registry{
		Candidates: map[string]*health.Entry{
			"claude-opus":     {Last: &probe.Result{At: now.Add(-5 * time.Minute), OK: true}},
			"codex-high":      {Last: &probe.Result{At: now.Add(-5 * time.Minute), OK: true}},
			"claude-headless": {Last: &probe.Result{At: now.Add(-5 * time.Minute), OK: true}},
		},
	}
	if err := stdHealth.Save(stdStateDir); err != nil {
		t.Fatal(err)
	}

	// Loop 2: custom fallbacks, primary currently restricted (decline held).
	ownLoopDir := filepath.Join(root, "loops", "beta")
	ownStateDir := filepath.Join(ownLoopDir, "state")
	if err := os.MkdirAll(ownStateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ownCfgPath := filepath.Join(ownLoopDir, "looptender.yaml")
	ownFbPath := filepath.Join(ownLoopDir, "fallbacks.yaml")
	ownFb := `version: 1
candidates:
  - id: codex-own
    provider: codex
    adapter: codex
    account: ` + acct2.ID + `
    group: codex-plus
    codex:
      cli: ` + fixtureCLI + `
      workdir: ` + projectDir + `
      model: gpt-5-codex
    probe:
      kind: codex
`
	if err := os.WriteFile(ownFbPath, []byte(ownFb), 0o600); err != nil {
		t.Fatal(err)
	}
	ownCfg := `version: 1
loop:
  name: example-beta
  state_dir: ` + ownStateDir + `
  adapter: bb
  provider: claude-code
  account: ` + acct1.ID + `
  group: claude-main
  fallbacks: ` + ownFbPath + `
  prompt: Continue fictional beta.
  bb:
    thread: thr_example_beta
    model: claude-opus-4
    cli: ` + fixtureCLI + `
`
	if err := os.WriteFile(ownCfgPath, []byte(ownCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(ownCfgPath); err != nil {
		t.Fatalf("load ownCfg: %v", err)
	}
	if err := control.Save(ownStateDir, control.File{Enabled: true, AwaitingUser: true}); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(ownStateDir, state.File{
		CheckedAt:         now.Add(-time.Minute),
		LastState:         "error",
		ActiveTarget:      state.Primary,
		DeclineHeldTarget: state.Primary,
	}); err != nil {
		t.Fatal(err)
	}
	ownHealth := &health.Registry{
		Candidates: map[string]*health.Entry{
			"codex-own": {Last: &probe.Result{At: now.Add(-3 * time.Minute), OK: true}},
		},
	}
	if err := ownHealth.Save(ownStateDir); err != nil {
		t.Fatal(err)
	}

	e1, err := registry.Add(regDir, "example-alpha", stdCfgPath, stdStateDir)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := registry.Add(regDir, "example-beta", ownCfgPath, ownStateDir)
	if err != nil {
		t.Fatal(err)
	}

	reader := &dockReader{
		ctx:           context.Background(),
		directory:     regDir,
		accountsDir:   accountsDir,
		refresh:       dockDefaultRefresh,
		staleAfter:    defaultStaleAfter,
		now:           func() time.Time { return now },
		routerOffline: true,
		query: func(context.Context, string, string, bool) daemonStatus {
			return daemonStatus{State: "stopped"}
		},
	}
	token := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := newDockServer(9090, dockTokenAuth{token: token}, reader)

	return &routePlanTestFixture{
		root:        root,
		routesFile:  routesFile,
		accountsDir: accountsDir,
		regDir:      regDir,
		now:         now,
		acct1:       acct1,
		acct2:       acct2,
		acct1Dir:    acct1Dir,
		acct2Dir:    acct2Dir,
		stdLoopKey:  dockKey(e1.ID),
		ownLoopKey:  dockKey(e2.ID),
		reader:      reader,
		server:      srv,
		token:       token,
	}
}

func TestDockRoutePlanEndpointStandardLoopAndPrivacy(t *testing.T) {
	fx := newRoutePlanTestFixture(t)

	// 1. GET /api/routes/plan?scope=standard&limited=1
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9090/"+fx.token+"/api/routes/plan?scope=standard&limited=1", nil)
	req.Host = "127.0.0.1:9090"
	rec := httptest.NewRecorder()
	fx.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET standard status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var plan routeplan.PlanResult
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if plan.Scope != routeplan.ScopeStandard || len(plan.Ladder) != 3 {
		t.Fatalf("unexpected plan: scope=%q len=%d", plan.Scope, len(plan.Ladder))
	}
	if plan.Armed.State != routeplan.ArmedReady {
		t.Fatalf("armed = %+v, want armed", plan.Armed)
	}
	if plan.Usage.Loops != 1 || plan.Usage.Custom != 1 {
		t.Fatalf("usage = %+v, want 1 standard + 1 custom", plan.Usage)
	}
	if plan.Simulation == nil || plan.Simulation.Outcome != routeplan.OutcomeTakesOver || plan.Simulation.WinnerID != "codex-high" {
		t.Fatalf("sim = %+v, want codex-high takes over", plan.Simulation)
	}
	if plan.Revision == "" {
		t.Fatalf("expected non-empty revision")
	}

	// Verify opaque handles (32 hex chars, not raw catalog ID) and ZERO private leakage.
	handleRe := regexp.MustCompile(`^[0-9a-f]{32}$`)
	if !handleRe.MatchString(plan.Ladder[0].AccountHandle) || plan.Ladder[0].AccountHandle == fx.acct1.ID {
		t.Fatalf("expected opaque handle, got %q (raw ID %q)", plan.Ladder[0].AccountHandle, fx.acct1.ID)
	}
	if plan.Ladder[0].AccountLabel != "Personal Claude" || plan.Ladder[1].AccountLabel != "Codex Plus" {
		t.Fatalf("unexpected labels: %q, %q", plan.Ladder[0].AccountLabel, plan.Ladder[1].AccountLabel)
	}
	rawBody := rec.Body.String()
	for _, secret := range []string{fx.acct1.ID, fx.acct2.ID, fx.acct1Dir, fx.acct2Dir, fx.root, "alice@example.com", "bob@example.com", fx.routesFile} {
		if strings.Contains(rawBody, secret) {
			t.Fatalf("privacy leak: response contained %q", secret)
		}
	}

	// 2. GET /api/v1/routes/plan?scope=loop&loop=<beta>&limited=1 -> restricted primary STOPS instead of failing over!
	reqBeta := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9090/"+fx.token+"/api/v1/routes/plan?scope=loop&loop="+fx.ownLoopKey+"&limited=1", nil)
	reqBeta.Host = "127.0.0.1:9090"
	recBeta := httptest.NewRecorder()
	fx.server.ServeHTTP(recBeta, reqBeta)
	if recBeta.Code != http.StatusOK {
		t.Fatalf("GET beta status = %d, body = %s", recBeta.Code, recBeta.Body.String())
	}
	var betaPlan routeplan.PlanResult
	if err := json.Unmarshal(recBeta.Body.Bytes(), &betaPlan); err != nil {
		t.Fatalf("unmarshal beta: %v", err)
	}
	if betaPlan.Scope != routeplan.ScopeLoop || betaPlan.LoopKey != fx.ownLoopKey {
		t.Fatalf("unexpected beta scope/key: %+v", betaPlan)
	}
	if betaPlan.Ladder[0].Badge != routeplan.BadgeRestricted {
		t.Fatalf("expected primary restricted badge, got %q", betaPlan.Ladder[0].Badge)
	}
	if betaPlan.Simulation == nil || betaPlan.Simulation.Outcome != routeplan.OutcomeStopsRefusal {
		t.Fatalf("expected restricted primary to stop refusal, got %+v", betaPlan.Simulation)
	}

	// 3. GET /api/v1/dock includes routeLadder summary matching the planner.
	reqDock := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9090/"+fx.token+"/"+dockAPIPath, nil)
	reqDock.Host = "127.0.0.1:9090"
	recDock := httptest.NewRecorder()
	fx.server.ServeHTTP(recDock, reqDock)
	if recDock.Code != http.StatusOK {
		t.Fatalf("GET dock status = %d", recDock.Code)
	}
	var report dockReport
	if err := json.Unmarshal(recDock.Body.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal dock: %v", err)
	}
	if report.RouteLadder == nil || report.RouteLadder.Armed.State != routeplan.ArmedReady || len(report.RouteLadder.Ladder) != 3 {
		t.Fatalf("dock routeLadder = %+v", report.RouteLadder)
	}
}

func TestDockRoutePlanPostDraftReadOnlyAndValidation(t *testing.T) {
	fx := newRoutePlanTestFixture(t)
	beforeBytes, err := os.ReadFile(fx.routesFile)
	if err != nil {
		t.Fatal(err)
	}

	makePost := func(body string, goodHeaders bool) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9090/"+fx.token+"/api/routes/plan", strings.NewReader(body))
		r.Host = "127.0.0.1:9090"
		if goodHeaders {
			r.Header.Set("Origin", "http://127.0.0.1:9090")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Sec-Fetch-Mode", "cors")
			r.Header.Set("Sec-Fetch-Dest", "empty")
			r.Header.Set("Content-Type", "application/json")
		}
		return r
	}

	// 1. Valid unsaved draft reorder + disable preview succeeds and NEVER writes routes.yaml.
	body := `{"scope":"standard","limited":[1],"draft":{"order":["codex-high","claude-opus","claude-headless"],"disabled":["claude-opus"],"newThreadsEnabled":true}}`
	rec := httptest.NewRecorder()
	fx.server.ServeHTTP(rec, makePost(body, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST draft status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var draftPlan routeplan.PlanResult
	if err := json.Unmarshal(rec.Body.Bytes(), &draftPlan); err != nil {
		t.Fatalf("unmarshal draft: %v", err)
	}
	if !draftPlan.Draft || draftPlan.Ladder[0].ID != "codex-high" || !draftPlan.Ladder[1].Disabled {
		t.Fatalf("unexpected draft ladder: %+v", draftPlan.Ladder)
	}
	if draftPlan.Simulation == nil || draftPlan.Simulation.WinnerID != "claude-headless" {
		t.Fatalf("expected claude-headless to win after disabling claude-opus, got %+v", draftPlan.Simulation)
	}
	afterBytes, err := os.ReadFile(fx.routesFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("read-only draft preview mutated routes.yaml on disk!")
	}

	// 2. Read-only panelHandler (changes == nil) ALSO allows read-only POST /api/routes/plan behind session + panelAllowPost.
	pState, err := newPanelState(9090, time.Minute, func() time.Time { return fx.now })
	if err != nil {
		t.Fatal(err)
	}
	openingAddr, _, err := pState.mint("", false)
	if err != nil {
		t.Fatal(err)
	}
	code := strings.TrimPrefix(openingAddr, pState.base()+"/open/")
	if _, ok := pState.redeem(code); !ok {
		t.Fatal("redeem failed")
	}
	session, err := pState.newSession()
	if err != nil {
		t.Fatal(err)
	}
	ph := &panelHandler{
		state: pState,
		guard: newDockGuard(9090),
		page:  fx.server,
		// changes intentionally nil (read-only panel)
	}
	panelPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9090"+pState.pagePath()+"api/routes/plan", strings.NewReader(body))
	panelPost.Host = "127.0.0.1:9090"
	panelPost.Header.Set("Origin", "http://127.0.0.1:9090")
	panelPost.Header.Set("Sec-Fetch-Site", "same-origin")
	panelPost.Header.Set("Sec-Fetch-Mode", "cors")
	panelPost.Header.Set("Sec-Fetch-Dest", "empty")
	panelPost.Header.Set("Content-Type", "application/json")
	panelPost.AddCookie(&http.Cookie{Name: panelCookieName, Value: session})
	panelRec := httptest.NewRecorder()
	ph.ServeHTTP(panelRec, panelPost)
	if panelRec.Code != http.StatusOK {
		t.Fatalf("read-only panel POST route plan status = %d, body = %s", panelRec.Code, panelRec.Body.String())
	}

	// 3. Reject missing fetch metadata / cross-origin POST and oversized Content-Length upfront (403).
	badOriginRec := httptest.NewRecorder()
	fx.server.ServeHTTP(badOriginRec, makePost(body, false))
	if badOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for POST without panelAllowPost headers, got %d", badOriginRec.Code)
	}
	oversized := `{"scope":"standard","draft":{"order":["` + strings.Repeat("a", routePlanMaxBody) + `"]}}`
	overCLRec := httptest.NewRecorder()
	fx.server.ServeHTTP(overCLRec, makePost(oversized, true))
	if overCLRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for oversized Content-Length, got %d", overCLRec.Code)
	}
	// Chunked oversized body (ContentLength == -1) is rejected by http.MaxBytesReader (400).
	chunkedReq := makePost(oversized, true)
	chunkedReq.ContentLength = -1
	chunkedRec := httptest.NewRecorder()
	fx.server.ServeHTTP(chunkedRec, chunkedReq)
	if chunkedRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized chunked body, got %d", chunkedRec.Code)
	}

	// 4. Reject partial draft orders, loop primary move/disable, malformed drafts, unknown/duplicate keys, and out-of-range ranks (400).
	badBodies := []string{
		`{"scope":"standard","draft":{"order":["codex-high"]}}`,
		`{"scope":"standard","draft":{"order":["injected-unknown-route","claude-opus","claude-headless"]}}`,
		`{"scope":"standard","draft":{"order":["codex-high","codex-high","claude-headless"]}}`,
		`{"scope":"loop","loop":"` + fx.ownLoopKey + `","draft":{"order":["codex-own","primary"]}}`,
		`{"scope":"loop","loop":"` + fx.ownLoopKey + `","draft":{"disabled":["primary"]}}`,
		`{"scope":"standard","unknownField":true}`,
		`{"scope":"standard","scope":"loop"}`,
		`{"scope":"standard","limited":[0]}`,
		`{"scope":"standard","limited":[99]}`,
		`{"scope":"loop","loop":"not-a-valid-key"}`,
	}
	for _, bad := range badBodies {
		r := httptest.NewRecorder()
		fx.server.ServeHTTP(r, makePost(bad, true))
		if r.Code != http.StatusBadRequest {
			t.Fatalf("body %.60q: status = %d, want 400", bad, r.Code)
		}
	}

	// 5. Reject unknown loop handle with 404 and bad query params with 400.
	notFoundReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9090/"+fx.token+"/api/routes/plan?scope=loop&loop=l000000000000", nil)
	notFoundReq.Host = "127.0.0.1:9090"
	nfRec := httptest.NewRecorder()
	fx.server.ServeHTTP(nfRec, notFoundReq)
	if nfRec.Code != http.StatusNotFound {
		t.Fatalf("unknown loop status = %d, want 404", nfRec.Code)
	}

	badQueryReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9090/"+fx.token+"/api/routes/plan?scope=standard&limited=999", nil)
	badQueryReq.Host = "127.0.0.1:9090"
	bqRec := httptest.NewRecorder()
	fx.server.ServeHTTP(bqRec, badQueryReq)
	if bqRec.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range limited status = %d, want 400", bqRec.Code)
	}
}

func TestDockRoutePlanFailClosedArchiveAndProbeFreshness(t *testing.T) {
	fx := newRoutePlanTestFixture(t)
	stdStateDir := filepath.Join(fx.root, "loops", "alpha", "state")

	// 1. Future-skewed probe (+10m), stale ProbeOK (-7h > 6h default TTL),
	//    and stale unknown-reset rate_limit (-7h) are all ignored/expired cleanly.
	staleHealth := &health.Registry{
		Candidates: map[string]*health.Entry{
			"claude-opus":     {Last: &probe.Result{At: fx.now.Add(10 * time.Minute), OK: true}},
			"codex-high":      {Last: &probe.Result{At: fx.now.Add(-7 * time.Hour), OK: true}},
			"claude-headless": {Last: &probe.Result{At: fx.now.Add(-7 * time.Hour), OK: false, ErrorClass: "rate_limit"}},
		},
	}
	if err := staleHealth.Save(stdStateDir); err != nil {
		t.Fatal(err)
	}
	plan, err := fx.reader.routePlan(routePlanRequest{Scope: routeplan.ScopeStandard})
	if err != nil {
		t.Fatalf("routePlan stale/skewed: %v", err)
	}
	for _, r := range plan.Ladder {
		if r.Probe.Status != routeplan.ProbeNone {
			t.Fatalf("rung %q: expected ProbeNone after skew/stale expiry, got %+v", r.ID, r.Probe)
		}
		if r.Limit.Active {
			t.Fatalf("rung %q: expected stale unknown-reset rate_limit expired, got %+v", r.ID, r.Limit)
		}
		if r.Badge != routeplan.BadgeNeedsTest {
			t.Fatalf("rung %q: expected needs_test badge, got %q", r.ID, r.Badge)
		}
	}

	// Fresh unknown-reset rate_limit (-10m) stays active as limit_unknown.
	freshRL := &health.Registry{
		Candidates: map[string]*health.Entry{
			"claude-opus":     {Last: &probe.Result{At: fx.now.Add(-5 * time.Minute), OK: true}},
			"codex-high":      {Last: &probe.Result{At: fx.now.Add(-5 * time.Minute), OK: true}},
			"claude-headless": {Last: &probe.Result{At: fx.now.Add(-10 * time.Minute), OK: false, ErrorClass: "rate_limit"}},
		},
	}
	if err := freshRL.Save(stdStateDir); err != nil {
		t.Fatal(err)
	}
	planFresh, err := fx.reader.routePlan(routePlanRequest{Scope: routeplan.ScopeStandard})
	if err != nil {
		t.Fatalf("routePlan fresh rate_limit: %v", err)
	}
	if !planFresh.Ladder[2].Limit.Active || planFresh.Ladder[2].Badge != routeplan.BadgeLimitUnknown {
		t.Fatalf("expected fresh unknown-reset rate_limit active as limit_unknown, got %+v", planFresh.Ladder[2])
	}

	// 2. Corrupt archive.json on the standard-following loop fails closed:
	//    the loop is excluded from standard Usage.Loops and probe aggregation.
	if err := os.WriteFile(filepath.Join(stdStateDir, control.ArchiveFileName), []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	planCorrupt, err := fx.reader.routePlan(routePlanRequest{Scope: routeplan.ScopeStandard})
	if err != nil {
		t.Fatalf("routePlan corrupt archive: %v", err)
	}
	if planCorrupt.Usage.Loops != 0 {
		t.Fatalf("corrupt archive.json loop must fail closed and not count in Usage.Loops, got %+v", planCorrupt.Usage)
	}
	if planCorrupt.Ladder[0].Probe.Status != routeplan.ProbeNone {
		t.Fatalf("corrupt archive.json loop must not supply probes, got %+v", planCorrupt.Ladder[0].Probe)
	}
}

func TestDockRoutePlanSwitchAtAndAccountQuota(t *testing.T) {
	fx := newRoutePlanTestFixture(t)

	// Re-write standard routes.yaml with switch_at on claude-opus (0.85) and codex-high (0.90).
	routesYAML := `version: 1
routes:
  - id: claude-opus
    provider: claude-code
    model: claude-opus-4
    effort: high
    group: claude-personal
    account: ` + fx.acct1.ID + `
    enter: same_conversation
    switch_at: 0.85
  - id: codex-high
    provider: codex
    model: gpt-5.4
    effort: high
    group: codex-plus
    account: ` + fx.acct2.ID + `
    enter: new_conversation
    switch_at: 0.90
  - id: claude-headless
    provider: claude-code
    model: claude-sonnet-4
    group: claude-backup
    enter: headless
    account_dir: ` + fx.acct1Dir + `
`
	if err := os.WriteFile(fx.routesFile, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// Publish fresh Claude quota (88% used) for acct1 and fresh Codex quota (42% used) for acct2.
	f, err := accounts.Load(fx.accountsDir)
	if err != nil {
		t.Fatal(err)
	}
	env := os.Environ()
	bound1, ok := accounts.Bound(f, fx.acct1, env)
	if !ok {
		t.Fatal("expected acct1 bound")
	}
	bound2, ok := accounts.Bound(f, fx.acct2, env)
	if !ok {
		t.Fatal("expected acct2 bound")
	}
	futureReset := fx.now.Add(2 * time.Hour)
	dur300 := int64(300)
	if err := accounts.PublishClaudeQuota(fx.accountsDir, fx.acct1, bound1, accounts.QuotaAttempt{
		At: fx.now.Add(-5 * time.Minute),
		Details: &accounts.QuotaDetails{
			Buckets: []accounts.QuotaBucket{
				{Key: "five_hour", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 88, DurationMinutes: &dur300, ResetsAt: &futureReset}}},
			},
		},
	}, env, func() error { return nil }); err != nil {
		t.Fatalf("PublishClaudeQuota: %v", err)
	}
	if err := accounts.PublishQuota(fx.accountsDir, fx.acct2, bound2, accounts.QuotaAttempt{
		At: fx.now.Add(-5 * time.Minute),
		Windows: []accounts.QuotaWindow{
			{Name: "primary", UsedPercent: 42, DurationMinutes: &dur300, ResetsAt: &futureReset},
		},
	}, env, func() error { return nil }); err != nil {
		t.Fatalf("PublishQuota: %v", err)
	}

	// 1. GET /api/routes/plan exposes switchAt and live usedPercent from saved caches.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9090/"+fx.token+"/api/routes/plan?scope=standard&limited=1", nil)
	req.Host = "127.0.0.1:9090"
	rec := httptest.NewRecorder()
	fx.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/routes/plan status = %d body=%s", rec.Code, rec.Body.String())
	}
	var plan routeplan.PlanResult
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("unmarshal plan: %v", err)
	}
	if plan.Ladder[0].SwitchAt != 0.85 || plan.Ladder[0].UsedPercent == nil || *plan.Ladder[0].UsedPercent != 88 {
		t.Fatalf("unexpected r1 switchAt/usedPercent: %+v", plan.Ladder[0])
	}
	if plan.Ladder[1].SwitchAt != 0.90 || plan.Ladder[1].UsedPercent == nil || *plan.Ladder[1].UsedPercent != 42 {
		t.Fatalf("unexpected r2 switchAt/usedPercent: %+v", plan.Ladder[1])
	}
	if plan.Ladder[2].SwitchAt != 0 || plan.Ladder[2].UsedPercent != nil {
		t.Fatalf("unexpected r3 switchAt/usedPercent: %+v", plan.Ladder[2])
	}
	if plan.Simulation == nil || plan.Simulation.WinnerID != "codex-high" || !strings.Contains(plan.Simulation.Verdict, "88% usage (switch_at 85%)") {
		t.Fatalf("unexpected threshold simulation: %+v", plan.Simulation)
	}

	// 2. POST /api/routes/plan with draft.switchAt previews lowering codex-high threshold below its 42% live usage.
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9090/"+fx.token+"/api/routes/plan", strings.NewReader(body))
		r.Host = "127.0.0.1:9090"
		r.Header.Set("Origin", "http://127.0.0.1:9090")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Sec-Fetch-Dest", "empty")
		r.Header.Set("Sec-Fetch-Mode", "cors")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		fx.server.ServeHTTP(w, r)
		return w
	}
	wDraft := post(`{"scope":"standard","limited":[1],"draft":{"switchAt":{"codex-high":0.40}}}`)
	if wDraft.Code != http.StatusOK {
		t.Fatalf("POST draft.switchAt status = %d body=%s", wDraft.Code, wDraft.Body.String())
	}
	var draftPlan routeplan.PlanResult
	if err := json.Unmarshal(wDraft.Body.Bytes(), &draftPlan); err != nil {
		t.Fatal(err)
	}
	if draftPlan.Ladder[1].SwitchAt != 0.40 {
		t.Fatalf("expected draft switchAt 0.40 on codex-high, got %+v", draftPlan.Ladder[1])
	}
	if draftPlan.Simulation == nil || draftPlan.Simulation.WinnerID != "claude-headless" {
		t.Fatalf("expected codex-high skipped at 42%% >= 40%% switch_at and claude-headless to win, got %+v", draftPlan.Simulation)
	}

	// Reject malformed draft.switchAt payloads (null, non-number, out-of-range, unknown ID, duplicate keys).
	for _, bad := range []string{
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":null}}}`,
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":"0.85"}}}`,
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":true}}}`,
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":[]}}}`,
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":{}}}}`,
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":-0.1}}}`,
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":1.1}}}`,
		`{"scope":"standard","draft":{"switchAt":{"unknown-id":0.8}}}`,
		`{"scope":"standard","draft":{"switchAt":{"claude-opus":0.8,"claude-opus":0.9}}}`,
	} {
		if w := post(bad); w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d", bad, w.Code)
		}
	}

	// 3. tickAccountQuota reads the saved local caches read-only without spawning CLIs,
	//    and fails closed when readings become stale or provider is unsupported (antigravity).
	oldDir, oldNow := usageWatchAccountsDir, accountQuotaNow
	usageWatchAccountsDir = fx.accountsDir
	accountQuotaNow = func() time.Time { return fx.now }
	t.Cleanup(func() {
		usageWatchAccountsDir = oldDir
		accountQuotaNow = oldNow
	})

	u1, ok1 := tickAccountQuota(fx.acct1.ID)
	if !ok1 || u1.Source != probe.UsageSourceClaude || len(u1.Windows) != 1 || u1.Windows[0].Used != 0.88 {
		t.Fatalf("tickAccountQuota(claude) = (%+v, %v)", u1, ok1)
	}
	u2, ok2 := tickAccountQuota(fx.acct2.ID)
	if !ok2 || u2.Source != probe.UsageSourceCodex || len(u2.Windows) != 1 || u2.Windows[0].Used != 0.42 {
		t.Fatalf("tickAccountQuota(codex) = (%+v, %v)", u2, ok2)
	}
	if _, okBad := tickAccountQuota("not-a-valid-id"); okBad {
		t.Fatal("expected invalid account ID to fail closed")
	}
	// Antigravity quota views must fail closed in quotaViewToProbeUsage.
	agAt := fx.now.Add(-5 * time.Minute)
	agQV := accounts.QuotaView{
		State:       "reported",
		Source:      accounts.AntigravityQuotaSource,
		Freshness:   "provider_unknown",
		RetrievedAt: &agAt,
		Summary:     &accounts.QuotaSummary{State: "reported"},
		Details: &accounts.QuotaDetails{
			Buckets: []accounts.QuotaBucket{
				{Key: "gemini-5h", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 25, ResetsAt: &futureReset}}},
				{Key: "3p-5h", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 95, ResetsAt: &futureReset}}},
			},
		},
	}
	if _, okAG := quotaViewToProbeUsage("antigravity", agQV, fx.now); okAG {
		t.Fatal("expected quotaViewToProbeUsage to fail closed for antigravity")
	}
	// Antigravity usedPercent in routeplan filters by model family (never mixes 3p and gemini).
	agEntry := accounts.Entry{ID: "ag111111111111111111111111111111", Label: "AG", Provider: "antigravity"}
	agCat := &accounts.File{Entries: []accounts.Entry{agEntry}}
	agMap := buildRoutePlanAccountMap(agCat, accounts.View{}, map[string]accounts.QuotaView{agEntry.ID: agQV}, nil, fx.now)
	agMeta := agMap[agEntry.ID]
	geminiRung := routeplan.RungInput{ID: "ag-gem", Provider: "antigravity", Model: "gemini-3-pro"}
	applyAccountMetaToRung(&geminiRung, agMeta, true)
	if geminiRung.UsedPercent == nil || *geminiRung.UsedPercent != 25 {
		t.Fatalf("expected gemini rung usedPercent=25 (not 95 from 3p bucket), got %v", geminiRung.UsedPercent)
	}
	thirdPartyRung := routeplan.RungInput{ID: "ag-3p", Provider: "antigravity", Model: "claude-sonnet-4"}
	applyAccountMetaToRung(&thirdPartyRung, agMeta, true)
	if thirdPartyRung.UsedPercent == nil || *thirdPartyRung.UsedPercent != 95 {
		t.Fatalf("expected 3p rung usedPercent=95, got %v", thirdPartyRung.UsedPercent)
	}
	unknownRung := routeplan.RungInput{ID: "ag-unk", Provider: "antigravity", Model: "custom-model"}
	applyAccountMetaToRung(&unknownRung, agMeta, true)
	if unknownRung.UsedPercent != nil {
		t.Fatalf("expected unknown antigravity model family to omit usedPercent, got %v", *unknownRung.UsedPercent)
	}
	// Advance past Codex 30m freshness -> Codex reading becomes stale and fails closed.
	accountQuotaNow = func() time.Time { return fx.now.Add(40 * time.Minute) }
	if _, okStale := tickAccountQuota(fx.acct2.ID); okStale {
		t.Fatal("expected stale Codex quota reading (>30m) to fail closed")
	}
	// Advance past window reset -> both Claude and Codex windows ended -> fail closed.
	accountQuotaNow = func() time.Time { return fx.now.Add(3 * time.Hour) }
	if _, okEnded := tickAccountQuota(fx.acct1.ID); okEnded {
		t.Fatal("expected ended Claude window to fail closed")
	}
}
