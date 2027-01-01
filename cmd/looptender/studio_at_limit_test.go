package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestStudioAtLimitText(t *testing.T) {
	codex := decide.LimitRoute{ID: "codex-b", Provider: "codex", Model: "gpt-5.3-codex"}
	claude := decide.LimitRoute{ID: "claude-a", Provider: "claude-code", Model: "claude-opus-5-5", NewThread: true}
	on := decide.Control{Enabled: true}
	facts := func(list, provider string, routes ...decide.LimitRoute) decide.LimitFacts {
		f := decide.LimitFacts{Control: on, List: list, Provider: provider, FailoverOn: []string{"rate_limit"}, Routes: routes, Meets: len(routes) > 0, NewThreadsMax: 3, WaitIfResetWithin: 30 * time.Minute}
		for _, r := range routes {
			f.Healthy = append(f.Healthy, r.ID)
		}
		return f
	}
	pointed := &studioSwitching{On: true, pointed: []string{"/example/.claude"}}
	tests := []struct {
		name        string
		in          atLimitFacts
		sw          *studioSwitching
		identifiers bool
		text        string
		routeID     string
		detail      string
	}{
		{"same provider", atLimitFacts{facts: facts("own", "codex", codex)}, nil, true, "next: Codex · gpt-5.3-codex", "codex-b", "within 30m0s, it waits instead"},
		{"other provider in a new thread", atLimitFacts{facts: facts("standard", "codex", claude)}, nil, false, "next: Claude Code · claude-opus-5-5 · new BB thread · other provider", "", "at most once an hour"},
		{"no list", atLimitFacts{facts: facts("none", "codex")}, nil, false, "waits for reset · no other route", "", "holds for you after one re-prompt"},
		{"router serving this session's folder", atLimitFacts{facts: facts("none", "claude-code"), claudeDir: "/example/.claude"}, pointed, false, "waits for reset · no other route", "", "router moves it"},
		{"router on, another folder", atLimitFacts{facts: facts("none", "claude-code"), claudeDir: "/example/other"}, pointed, false, "waits for reset · no other route", "", "This loop has no other routes."},
		{"handoff off", atLimitFacts{facts: func() decide.LimitFacts { f := facts("own", "codex", codex); f.FailoverOn = nil; return f }()}, nil, false, "waits for reset · handoff off", "", "failover_on"},
		{"none ready", atLimitFacts{facts: func() decide.LimitFacts { f := facts("own", "codex", codex); f.Healthy, f.Meets = nil, false; return f }()}, nil, false, "waits for reset · none ready", "", "passed its last check"},
		{"new-thread attempt unconfirmed", atLimitFacts{facts: func() decide.LimitFacts { f := facts("own", "codex", codex); f.NewThreadPending = true; return f }()}, nil, false, "holds for you · new BB thread unconfirmed", "", "has not been confirmed"},
		{"new-thread cap used", atLimitFacts{facts: func() decide.LimitFacts { f := facts("own", "codex", claude); f.NewThreadsUsed = 3; return f }()}, nil, false, "holds for you · new-thread cap used", "", "max_new_threads"},
		{"held", atLimitFacts{facts: decide.LimitFacts{Control: decide.Control{Enabled: true, Paused: true}}}, nil, false, "held · no move until resumed", "", "still checked"},
		{"stopped", atLimitFacts{facts: decide.LimitFacts{Control: decide.Control{Enabled: true, Stop: true}}}, nil, false, "stopped", "", "stop was asked"},
		{"completed", atLimitFacts{facts: decide.LimitFacts{Control: decide.Control{Enabled: true, Completed: true}}}, nil, false, "completed", "", "complete"},
		{"disabled", atLimitFacts{facts: decide.LimitFacts{}}, nil, false, "disabled", "", "disabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := tt.in
			got := studioAtLimitOf(&in, tt.sw, tt.identifiers)
			if got.Text != tt.text || got.RouteID != tt.routeID || !strings.Contains(got.Detail, tt.detail) {
				t.Fatalf("studioAtLimitOf() = %+v, want text %q routeId %q detail with %q", got, tt.text, tt.routeID, tt.detail)
			}
			if got.Router != strings.Contains(tt.detail, "router moves") {
				t.Fatalf("router = %v", got.Router)
			}
		})
	}
	if studioAtLimitOf(nil, nil, false) != nil {
		t.Fatal("no facts must give no line")
	}
}

type atLimitWorld struct {
	root, cli, project, acctDir string
	now                         time.Time
	reg                         *health.Registry
}

func newAtLimitWorld(t *testing.T, routesYAML string) *atLimitWorld {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &atLimitWorld{root: root, now: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	w.cli = filepath.Join(w.root, "fixture-cli")
	w.acctDir = filepath.Join(w.root, "claude-b")
	w.project = filepath.Join(w.root, "example-project")
	for _, d := range []string{w.acctDir, w.project, filepath.Join(w.root, "accounts")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(w.cli, []byte("fictional stand-in\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	prev := usageWatchAccountsDir
	usageWatchAccountsDir = filepath.Join(w.root, "accounts")
	t.Cleanup(func() { usageWatchAccountsDir = prev })
	routesPath := filepath.Join(w.root, "routes.yaml")
	t.Setenv(envvar.RoutesFile.Name(), routesPath)
	t.Setenv(envvar.RoutesFile.Legacy(), "")
	if err := os.WriteFile(routesPath, []byte(strings.ReplaceAll(routesYAML, "ACCOUNT_DIR", w.acctDir)), 0o600); err != nil {
		t.Fatal(err)
	}
	w.reg = &health.Registry{Candidates: map[string]*health.Entry{}}
	return w
}

func (w *atLimitWorld) healthy(ids ...string) {
	for _, id := range ids {
		w.reg.Candidates[id] = &health.Entry{Last: &probe.Result{At: w.now.Add(-time.Minute), OK: true}}
	}
}

func (w *atLimitWorld) loop(t *testing.T, name, body string) *config.Config {
	t.Helper()
	dir := filepath.Join(w.root, name)
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "looptender.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nloop:\n  name: "+name+"\n  state_dir: "+stateDir+"\n  prompt: Continue the fictional task.\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return cfg
}

func (w *atLimitWorld) codexLoop(extra string) string {
	return "  adapter: codex\n  provider: codex\n  group: codex-a\n  codex:\n    cli: " + w.cli + "\n    workdir: " + w.project + "\n    model: gpt-5.3-codex\n" + extra
}

func (w *atLimitWorld) line(t *testing.T, cfg *config.Config, controls *clientControls) *studioAtLimit {
	t.Helper()
	return studioAtLimitOf(atLimitFactsOf(cfg, w.reg, controls, w.now), nil, false)
}

const headlessClaudeRoute = `version: 1
routes:
  - id: claude-headless
    provider: claude-code
    model: claude-sonnet-5-5
    switch_at: 0.7
    group: claude-b
    account_dir: ACCOUNT_DIR
    enter: headless
`

func TestAtLimitFactsResolveRoutesForTheLoop(t *testing.T) {
	w := newAtLimitWorld(t, headlessClaudeRoute)
	w.healthy("claude-headless")
	enabled := &clientControls{Enabled: true}
	headless := w.loop(t, "example-headless", "  routes: standard\n"+w.codexLoop(""))
	thread := w.loop(t, "example-thread", "  routes: standard\n  adapter: bb\n  provider: codex\n  group: codex-a\n  bb:\n    thread: thr_example_thread\n    model: gpt-5.3-codex\n    cli: "+w.cli+"\n")

	if got := w.line(t, headless, enabled).Text; got != "next: Claude Code · claude-sonnet-5-5 · other provider" {
		t.Fatalf("headless loop = %q", got)
	}
	if got := w.line(t, thread, enabled); got.Kind != "waits" || got.Why != decide.AtLimitWhyNotHere {
		t.Fatalf("BB thread = %+v", got)
	}
	for _, tc := range []struct {
		controls *clientControls
		text     string
	}{
		{&clientControls{Enabled: true, AwaitingUser: true}, "held · no move until resumed"},
		{&clientControls{Enabled: true, Paused: true}, "held · no move until resumed"},
		{&clientControls{Enabled: true, Stop: true}, "stopped"},
		{&clientControls{Enabled: true, Completed: true}, "completed"},
		{&clientControls{}, "disabled"},
	} {
		if got := w.line(t, headless, tc.controls).Text; got != tc.text {
			t.Fatalf("controls %+v = %q, want %q", *tc.controls, got, tc.text)
		}
	}
	if atLimitFactsOf(headless, nil, enabled, w.now) != nil {
		t.Fatal("unreadable route checks must give no line")
	}
}

func TestAtLimitFactsSameGroupAndNewThreadCap(t *testing.T) {
	w := newAtLimitWorld(t, `version: 1
routes:
  - id: codex-same
    provider: codex
    model: gpt-5.3-codex
    group: codex-a
    account_dir: ACCOUNT_DIR
    enter: headless
`)
	w.healthy("codex-same")
	cfg := w.loop(t, "example-same-group", "  routes: standard\n"+w.codexLoop(""))
	if got := w.line(t, cfg, &clientControls{Enabled: true}); got.Kind != "waits" || got.Why != decide.AtLimitWhySameGroup || got.Text != "waits for reset · no other route" {
		t.Fatalf("same group = %+v", got)
	}

	fb := filepath.Join(w.root, "fallbacks.yaml")
	if err := os.WriteFile(fb, []byte("version: 1\ncandidates:\n  - id: claude-thread\n    provider: claude-code\n    adapter: bb\n    group: claude-b\n    bb:\n      new_thread: true\n      model: claude-opus-5-5\n      cli: "+w.cli+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	thread := w.loop(t, "example-new-thread", "  fallbacks: "+fb+"\n  adapter: bb\n  provider: codex\n  group: codex-a\n  bb:\n    thread: thr_example_capped\n    model: gpt-5.3-codex\n    cli: "+w.cli+"\n")
	w.healthy("claude-thread")
	if got := w.line(t, thread, &clientControls{Enabled: true}); got.Kind != "next" || !got.NewConversation {
		t.Fatalf("new thread before the cap = %+v", got)
	}
	if err := state.Save(thread.Loop.StateDir, state.File{ActiveTarget: state.Primary, NewThreadsCreated: thread.Loop.Limits.MaxNewThreads}); err != nil {
		t.Fatal(err)
	}
	if got := w.line(t, thread, &clientControls{Enabled: true}); got.Kind != "holds" || got.Why != decide.AtLimitWhyNewThreadCap {
		t.Fatalf("new thread with the cap used = %+v", got)
	}
}

func TestAtLimitReserveAndReadingFollowTheEngine(t *testing.T) {
	w := newAtLimitWorld(t, headlessClaudeRoute)
	w.healthy("claude-headless")
	var stated string
	if err := accounts.Update(usageWatchAccountsDir, func(f *accounts.File) error {
		e := accounts.NewEntry(*f, accounts.Entry{Label: "example-codex", Provider: "codex", Mode: "explicit_directory", Directory: w.acctDir, CLI: w.cli, Workdir: w.project}, "person", w.now, []string{"HOME=/example"})
		f.Entries = append(f.Entries, e)
		stated = e.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := accounts.SetReserve(usageWatchAccountsDir, stated, 20, true, accounts.ReserveChanger{By: "example-person", Caller: "person", Via: "command"}, w.now); err != nil {
		t.Fatal(err)
	}
	unstated := w.loop(t, "example-unstated", "  routes: standard\n"+w.codexLoop("  switch_at: 0.85\n"))
	withAccount := w.loop(t, "example-stated", "  routes: standard\n  account: "+stated+"\n"+w.codexLoop(""))
	if f := atLimitFactsOf(unstated, w.reg, &clientControls{Enabled: true}, w.now); f.facts.Reserve != 0 || f.facts.SwitchAt != 0.85 {
		t.Fatalf("a loop with no stated account must have no reserve: %+v", f.facts)
	}
	if f := atLimitFactsOf(withAccount, w.reg, &clientControls{Enabled: true}, w.now); f.facts.Reserve != 0.2 {
		t.Fatalf("stated account reserve = %v", f.facts.Reserve)
	}
	raised := w.loop(t, "example-raised", "  routes: standard\n  account: "+stated+"\n  timing:\n    enabled: false\n    reserve: 0.3\n"+w.codexLoop(""))
	if f := atLimitFactsOf(raised, w.reg, &clientControls{Enabled: true}, w.now); f.facts.Reserve != 0.3 {
		t.Fatalf("timing reserve must raise the account reserve: %v", f.facts.Reserve)
	}
	if err := state.Save(withAccount.Loop.StateDir, state.File{ActiveTarget: "claude-headless"}); err != nil {
		t.Fatal(err)
	}
	if f := atLimitFactsOf(withAccount, w.reg, &clientControls{Enabled: true}, w.now); f.facts.Reserve != 0 {
		t.Fatalf("a fallback route with no account has no reserve: %v", f.facts.Reserve)
	}
	if got := w.line(t, unstated, &clientControls{Enabled: true}); got.Early != "" || got.Text != "next: Claude Code · claude-sonnet-5-5 · other provider" {
		t.Fatalf("switch_at with no usage reading must not promise an early move: %+v", got)
	}
	w.reg.Candidates["primary"] = &health.Entry{Usage: &probe.Usage{At: w.now.Add(-time.Minute), Source: probe.UsageSourceCodex, Identity: probe.UsageIdentity(unstated.Loop.PrimaryCandidate()), Windows: []probe.UsageWindow{{Key: "5h", Used: 0.4}}}}
	if got := w.line(t, unstated, &clientControls{Enabled: true}); got.Early != decide.AtLimitEarlySwitchAt || got.EarlyAt != 85 {
		t.Fatalf("switch_at with a fresh reading = %+v", got)
	}
}

func TestStudioSnapshotAtLimitAndRouteOrderLoops(t *testing.T) {
	lim := func(list, provider string) *atLimitFacts {
		a := &atLimitFacts{facts: decide.LimitFacts{Control: decide.Control{Enabled: true}, List: list, Provider: provider, FailoverOn: []string{"rate_limit"}}}
		if provider == "claude-code" {
			a.claudeDir = "/example/.claude"
		}
		return a
	}
	following := dockLoop{Key: "k-follow", Name: "example-follow", Provider: "codex", Chain: dockChain{Standard: true}, atLimit: lim("standard", "codex")}
	own := dockLoop{Key: "k-own", Name: "example-own", Provider: "claude-code", atLimit: lim("none", "claude-code")}
	inactive := dockLoop{Key: "k-idle", Name: "example-idle", Inactive: true, Chain: dockChain{Standard: true}, atLimit: lim("standard", "codex")}
	archived := dockLoop{Key: "k-old", Name: "example-old", Chain: dockChain{Standard: true}, Archived: &archiveView{}, atLimit: lim("standard", "codex")}
	r := dockReport{Loops: []dockLoop{following, own, inactive, archived}, routerSwitching: &studioSwitching{On: true, pointed: []string{"/example/.claude"}}}
	s := buildStudioSnapshot(r, "test")
	if s.Accounts.RouteOrderLoops == nil || *s.Accounts.RouteOrderLoops != 1 {
		t.Fatalf("routeOrderLoops = %v, want 1 (inactive and archived loops do not count)", s.Accounts.RouteOrderLoops)
	}
	got := map[string]*studioAtLimit{}
	for _, l := range s.Loops {
		got[l.Key] = l.AtLimit
	}
	if a := got["k-follow"]; a == nil || a.Why != decide.AtLimitWhyListEmpty || a.Router {
		t.Fatalf("following loop = %+v", a)
	}
	if a := got["k-own"]; a == nil || !a.Router || !strings.Contains(a.Detail, "router moves it") {
		t.Fatalf("Claude Code loop on the router's folder = %+v", a)
	}
	if got["k-idle"] != nil || got["k-old"] != nil {
		t.Fatalf("inactive and archived loops carry no line: %+v %+v", got["k-idle"], got["k-old"])
	}
}

func TestAtLimitFactsUseTheRouteTheLoopIsOn(t *testing.T) {
	w := newAtLimitWorld(t, headlessClaudeRoute)
	w.healthy("claude-headless")
	cfg := w.loop(t, "example-moved", "  routes: standard\n"+w.codexLoop("  switch_at: 0.9\n"))
	if err := state.Save(cfg.Loop.StateDir, state.File{ActiveTarget: "claude-headless"}); err != nil {
		t.Fatal(err)
	}
	f := atLimitFactsOf(cfg, w.reg, &clientControls{Enabled: true}, w.now)
	if f.facts.SwitchAt != 0.7 || f.facts.Provider != "claude-code" {
		t.Fatalf("facts on a fallback route = %+v", f.facts)
	}
	if got := studioAtLimitOf(f, nil, false); got.Kind != "waits" {
		t.Fatalf("a loop on its only route has nowhere to go: %+v", got)
	}
}

func TestAtLimitFactsRouteSwitchedOffInDefaultOrder(t *testing.T) {
	w := newAtLimitWorld(t, strings.Replace(headlessClaudeRoute, "    enter: headless\n", "    enter: headless\n    disabled: true\n", 1))
	w.healthy("claude-headless")
	cfg := w.loop(t, "example-off", "  routes: standard\n"+w.codexLoop(""))
	if got := w.line(t, cfg, &clientControls{Enabled: true}); got.Kind != "waits" || got.Why != decide.AtLimitWhyAllOff {
		t.Fatalf("a switched-off route = %+v", got)
	}
}
