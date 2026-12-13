package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
)

func TestStudioAtLimitText(t *testing.T) {
	codex := decide.LimitRoute{ID: "codex-b", Provider: "codex", Model: "gpt-5.3-codex", Enter: "headless"}
	claude := decide.LimitRoute{ID: "claude-a", Provider: "claude-code", Model: "claude-opus-5-5", Enter: "new_conversation"}
	facts := func(list, provider string, routes ...decide.LimitRoute) *decide.LimitFacts {
		f := &decide.LimitFacts{List: list, Provider: provider, FailoverOn: []string{"rate_limit"}, Routes: routes, Meets: len(routes) > 0}
		for _, r := range routes {
			f.Healthy = append(f.Healthy, r.ID)
		}
		return f
	}
	tests := []struct {
		name        string
		in          *decide.LimitFacts
		router      bool
		reserve     int
		identifiers bool
		text        string
		routeID     string
	}{
		{"same provider", facts("own", "codex", codex), false, 0, true, "next: Codex · gpt-5.3-codex", "codex-b"},
		{"other provider in a new thread", facts("standard", "codex", claude), false, 0, false, "next: Claude Code · claude-opus-5-5 · new thread · other provider", ""},
		{"reserve moves early", facts("own", "codex", codex), false, 20, false, "next at 80%: Codex · gpt-5.3-codex", ""},
		{"no list", facts("none", "codex"), false, 0, false, "waits for reset · no other route", ""},
		{"router covers only Claude Code", facts("none", "codex"), true, 0, false, "waits for reset · no other route", ""},
		{"router on a Claude Code loop", facts("none", "claude-code"), true, 0, false, "router, then waits for reset · no other route", ""},
		{"handoff off", &decide.LimitFacts{List: "own", Provider: "codex", Routes: []decide.LimitRoute{codex}, Healthy: []string{"codex-b"}, Meets: true}, false, 0, false, "waits for reset · handoff off", ""},
		{"none ready", &decide.LimitFacts{List: "own", Provider: "codex", FailoverOn: []string{"rate_limit"}, Routes: []decide.LimitRoute{codex}}, false, 0, false, "waits for reset · none ready", ""},
		{"held", &decide.LimitFacts{Held: true}, false, 0, false, "held · no move until resumed", ""},
		{"stopped", &decide.LimitFacts{Stopped: true}, false, 0, false, "stopped", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := studioAtLimitOf(tt.in, tt.router, tt.reserve, tt.identifiers)
			if got.Text != tt.text || got.RouteID != tt.routeID || got.Detail == "" {
				t.Fatalf("studioAtLimitOf() = %+v, want text %q routeId %q and a detail", got, tt.text, tt.routeID)
			}
		})
	}
	if studioAtLimitOf(nil, false, 0, false) != nil {
		t.Fatal("no facts must give no line")
	}
}

func TestAtLimitFactsResolveRoutesForTheLoop(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	root := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	cli := filepath.Join(root, "fixture-cli")
	acctDir := filepath.Join(root, "claude-b")
	project := filepath.Join(root, "example-project")
	for _, d := range []string{acctDir, project} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cli, []byte("fictional stand-in\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	routesPath := filepath.Join(root, "routes.yaml")
	t.Setenv(envvar.RoutesFile.Name(), routesPath)
	t.Setenv(envvar.RoutesFile.Legacy(), "")
	if err := os.WriteFile(routesPath, []byte(`version: 1
routes:
  - id: claude-headless
    provider: claude-code
    model: claude-sonnet-5-5
    group: claude-b
    account_dir: `+acctDir+`
    enter: headless
`), 0o600); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) *config.Config {
		dir := filepath.Join(root, name)
		stateDir := filepath.Join(dir, "state")
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "looptender.yaml")
		if err := os.WriteFile(path, []byte("version: 1\nloop:\n  name: "+name+"\n  state_dir: "+stateDir+"\n  routes: standard\n  prompt: Continue the fictional task.\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		return cfg
	}
	headless := write("example-headless", "  adapter: codex\n  provider: codex\n  group: codex-a\n  codex:\n    cli: "+cli+"\n    workdir: "+project+"\n    model: gpt-5.3-codex\n")
	thread := write("example-thread", "  adapter: bb\n  provider: codex\n  group: codex-a\n  bb:\n    thread: thr_example_thread\n    model: gpt-5.3-codex\n    cli: "+cli+"\n")
	reg := &health.Registry{Candidates: map[string]*health.Entry{"claude-headless": {Last: &probe.Result{At: now.Add(-time.Minute), OK: true}}}}
	controls := &clientControls{Enabled: true}

	hf := atLimitFactsOf(headless, reg, controls, now)
	if got := studioAtLimitOf(hf, false, 0, false).Text; got != "next: Claude Code · claude-sonnet-5-5 · other provider" {
		t.Fatalf("headless loop at a limit = %q", got)
	}
	tf := atLimitFactsOf(thread, reg, controls, now)
	if tf.Skipped == 0 || len(tf.Routes) != 0 {
		t.Fatalf("a BB thread must not resolve a headless route: %+v", tf)
	}
	if got := studioAtLimitOf(tf, false, 0, false); got.Kind != "waits" || got.Why != decide.AtLimitWhyNotHere {
		t.Fatalf("BB thread at a limit = %+v", got)
	}
	if got := studioAtLimitOf(atLimitFactsOf(headless, reg, &clientControls{Enabled: true, AwaitingUser: true}, now), false, 0, false).Kind; got != "held" {
		t.Fatalf("held loop kind = %q", got)
	}
	if got := studioAtLimitOf(atLimitFactsOf(headless, reg, &clientControls{Enabled: true, Stop: true}, now), false, 0, false).Kind; got != "stopped" {
		t.Fatalf("stopped loop kind = %q", got)
	}
}

func TestStudioSnapshotAtLimitAndRouteOrderLoops(t *testing.T) {
	following := dockLoop{Key: "k-follow", Name: "example-follow", Provider: "codex", Chain: dockChain{Standard: true}, atLimit: &decide.LimitFacts{List: "standard", Provider: "codex", FailoverOn: []string{"rate_limit"}}}
	own := dockLoop{Key: "k-own", Name: "example-own", Provider: "claude-code", Chain: dockChain{Entries: []dockChainEntry{{}, {}}}, atLimit: &decide.LimitFacts{List: "none", Provider: "claude-code", FailoverOn: []string{"rate_limit"}}}
	archived := dockLoop{Key: "k-old", Name: "example-old", Chain: dockChain{Standard: true}, Archived: &archiveView{}, atLimit: &decide.LimitFacts{List: "standard"}}
	r := dockReport{Loops: []dockLoop{following, own, archived}, routerSwitching: &studioSwitching{On: true},
		AccountUse:      []accountuse.AccountUse{{Handle: "claude-a", Label: "Claude A", Provider: "claude-code", Loops: []accountuse.LoopUse{{Loop: "example-own", Basis: accountuse.BasisStated}}}},
		accountReserves: map[string]int{"claude-a": 10}}
	s := buildStudioSnapshot(r, "test")
	if s.Accounts.RouteOrderLoops == nil || *s.Accounts.RouteOrderLoops != 1 {
		t.Fatalf("routeOrderLoops = %v, want 1 (archived loops do not count)", s.Accounts.RouteOrderLoops)
	}
	got := map[string]*studioAtLimit{}
	for _, l := range s.Loops {
		got[l.Key] = l.AtLimit
	}
	if a := got["k-follow"]; a == nil || a.Why != decide.AtLimitWhyListEmpty || a.Router {
		t.Fatalf("following loop = %+v", a)
	}
	if a := got["k-own"]; a == nil || !a.Router || a.Text != "router, then waits for reset · no other route" {
		t.Fatalf("Claude Code loop under the router = %+v", a)
	}
	if got["k-old"] != nil {
		t.Fatalf("archived loop must carry no line: %+v", got["k-old"])
	}
}
