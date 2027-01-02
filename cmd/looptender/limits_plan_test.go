package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/test/contract"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/capability"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

const limitsTestDefault = `version: 1
routes:
  - id: claude-medium
    provider: claude-code
    model: claude-sonnet-5-5
    effort: medium
    group: claude-sonnet
    enter: same_conversation
  - id: codex-new
    provider: codex
    model: gpt-5.3-codex
    effort: medium
    group: codex-a
    enter: new_conversation
    permission_mode: accept-edits
`

const limitsTestOwn = `version: 1
candidates:
  - id: codex-new
    provider: codex
    adapter: bb
    group: codex-a
    bb:
      new_thread: true
      model: gpt-5.3-codex
      reasoning: medium
      child_model: gpt-5.3-codex-mini
      child_reasoning: low
      cli: CLI
`

const limitsTestClaudeHeadless = "  adapter: claude\n  provider: claude-code\n  group: claude-opus\n  claude:\n    cli: CLI\n    workdir: WORKDIR\n    model: claude-opus-5-5\n    effort: high\n    permission_mode: acceptEdits\n"

const limitsTestWatched = "  adapter: sessionpipe\n  sessionpipe:\n    session: codex:01a10860-a43f-7ce2-b12f-a7911ae8a880\n    events_file: events.jsonl\n"

const limitsTestHeadlessSteps = `version: 1
candidates:
  - id: claude-medium
    provider: claude-code
    adapter: claude
    group: claude-sonnet
    claude: {cli: CLI, workdir: WORKDIR, model: claude-sonnet-5-5, effort: medium, permission_mode: acceptEdits}
  - id: codex-headless
    provider: codex
    adapter: codex
    group: codex-a
    codex: {cli: CLI, workdir: WORKDIR, model: gpt-5.3-codex}
`

const limitsTestMixed = limitsTestOwn + `  - id: codex-headless
    provider: codex
    adapter: codex
    group: codex-b
    codex: {cli: CLI, workdir: WORKDIR, model: gpt-5.3-codex, sandbox: workspace-write}
`

type limitsTestLoop struct {
	name    string
	routes  string
	own     string
	extra   string
	agent   string
	control control.File
	state   state.File
	health  map[string]*health.Entry
}

type limitsTestWorld struct {
	*atLimitWorld
	registry string
	entries  []registry.Entry

	permission string
	cfgs       map[string]*config.Config
}

func newLimitsTestWorld(t *testing.T, defaults string) *limitsTestWorld {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(control.SupervisedLoopVar, "")
	w := &limitsTestWorld{atLimitWorld: newAtLimitWorld(t, defaults), cfgs: map[string]*config.Config{}}
	w.registry = filepath.Join(w.root, "registry")
	if err := os.MkdirAll(w.registry, 0o700); err != nil {
		t.Fatal(err)
	}
	return w
}

func limitsWriteJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (w *limitsTestWorld) add(t *testing.T, l limitsTestLoop) {
	t.Helper()
	body := ""
	switch {
	case l.own != "":
		fb := filepath.Join(w.root, l.name+"-fallbacks.yaml")
		if err := os.WriteFile(fb, []byte(strings.NewReplacer("CLI", w.cli, "WORKDIR", w.project, "ACCOUNT_DIR", w.acctDir).Replace(l.own)), 0o600); err != nil {
			t.Fatal(err)
		}
		body = "  fallbacks: " + fb + "\n"
	case l.routes != "":
		body = l.routes
	}
	agent := "  adapter: bb\n  provider: claude-code\n  group: claude-opus\n  bb:\n    thread: thr_" + strings.ReplaceAll(l.name, "-", "_") + "\n    model: claude-opus-5-5\n    reasoning: high\n    cli: " + w.cli + "\n"
	if l.agent != "" {
		agent = strings.NewReplacer("CLI", w.cli, "WORKDIR", w.project, "ACCOUNT_DIR", w.acctDir).Replace(l.agent)
	}
	cfg := w.config(t, l, body+agent+l.extra)
	dir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if l.control.UpdatedAt.IsZero() {
		l.control.UpdatedAt = w.now.Add(-48 * time.Hour)
	}
	limitsWriteJSON(t, filepath.Join(dir, control.FileName), l.control)
	if l.state.CheckedAt.IsZero() {
		l.state.CheckedAt = w.now.Add(-2 * time.Minute)
	}
	if l.state.LastState == "" {
		l.state.LastState = "active"
	}
	if l.state.ActiveTarget == "" {
		l.state.ActiveTarget = state.Primary
	}
	if err := state.Save(dir, l.state); err != nil {
		t.Fatal(err)
	}
	if err := (&health.Registry{Candidates: l.health}).Save(dir); err != nil {
		t.Fatal(err)
	}
	w.entries = append(w.entries, registry.Entry{ID: fmt.Sprintf("loop_%032x", len(w.entries)+1), Loop: l.name, ConfigPath: filepath.Join(w.root, l.name, "looptender.yaml"), StateDir: dir})
	w.cfgs[l.name] = cfg
	w.register(t)
}

func (w *limitsTestWorld) register(t *testing.T) {
	t.Helper()
	limitsWriteJSON(t, filepath.Join(w.registry, registry.FileName), registry.File{SchemaVersion: 1, Entries: w.entries})
}

func (w *limitsTestWorld) config(t *testing.T, l limitsTestLoop, body string) *config.Config {
	t.Helper()
	if l.agent != limitsTestWatched {
		return w.loop(t, l.name, body)
	}
	dir := filepath.Join(w.root, l.name)
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "looptender.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nloop:\n  name: "+l.name+"\n  state_dir: "+filepath.Join(dir, "state")+"\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func (w *limitsTestWorld) plan(t *testing.T, identifiers bool, loop string) limitsPlan {
	t.Helper()
	p, err := buildLimitsPlan(context.Background(), limitsPlanOptions{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), loop: loop, identifiers: identifiers, now: w.now})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (w *limitsTestWorld) stateDir(name string) string {
	i := slices.IndexFunc(w.entries, func(e registry.Entry) bool { return e.Loop == name })
	return w.entries[i].StateDir
}

func (w *limitsTestWorld) one(t *testing.T, l limitsTestLoop) limitPlanLoop {
	t.Helper()
	w.add(t, l)
	p := w.plan(t, false, l.name)
	if len(p.Loops) != 1 {
		t.Fatalf("loops = %+v", p.Loops)
	}
	return p.Loops[0]
}

func (w *limitsTestWorld) passed(ids ...string) map[string]*health.Entry {
	out := map[string]*health.Entry{}
	for _, id := range ids {
		out[id] = w.checked(-20*time.Minute, true, "")
	}
	return out
}

func (w *limitsTestWorld) checked(ago time.Duration, ok bool, class string) *health.Entry {
	return &health.Entry{Last: &probe.Result{At: w.now.Add(ago), OK: ok, ErrorClass: class}, LastSched: w.now.Add(ago)}
}

func limitsOn() control.File { return control.File{Enabled: true} }

func limitsCodes(l limitPlanLoop) []string {
	out := []string{}
	for _, g := range l.Gaps {
		out = append(out, g.Code)
	}
	return out
}

func TestLimitsPlanGaps(t *testing.T) {
	standard := "  routes: standard\n  routes_allow:\n    - new_conversation\n"
	sameOnly := limitsTestDefault[:strings.Index(limitsTestDefault, "  - id: codex-new")]
	tests := []struct {
		code string
		run  func(*testing.T, *limitsTestWorld) limitPlanLoop
	}{
		{limitsGapNoFallback, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-none", control: limitsOn()})
		}},
		{limitsGapNeverChecked, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-never", own: limitsTestOwn, control: limitsOn()})
		}},
		{limitsGapCheckFailed, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-failed", own: limitsTestOwn, control: limitsOn(), health: map[string]*health.Entry{"codex-new": w.checked(-time.Hour, false, "auth")}})
		}},
		{limitsGapCheckOld, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-old", own: limitsTestOwn, control: limitsOn(), health: map[string]*health.Entry{"codex-new": w.checked(-90*24*time.Hour, true, "")}})
		}},
		{limitsGapSameLimit, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-same", own: strings.Replace(limitsTestOwn, "codex-a", "claude-opus", 1), control: limitsOn(), health: w.passed("codex-new")})
		}},
		{limitsGapHeld, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-held", own: limitsTestOwn, control: control.File{Enabled: true, AwaitingUser: true}, health: w.passed("codex-new")})
		}},
		{limitsGapCapSpent, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-cap", own: limitsTestOwn, control: limitsOn(), health: w.passed("codex-new"), state: state.File{NewThreadsCreated: 3}})
		}},
		{limitsGapMovingOff, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-off", own: limitsTestOwn, control: limitsOn(), health: w.passed("codex-new"), extra: "  errors:\n    failover_on: []\n"})
		}},
		{limitsGapOneAccount, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			w.setDefault(t, sameOnly)
			return w.one(t, limitsTestLoop{name: "example-one", routes: standard, control: limitsOn(), health: w.passed("claude-medium")})
		}},
		{limitsGapNotAllowed, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-not-allowed", routes: "  routes: standard\n", control: limitsOn(), health: w.passed("claude-medium")})
		}},
		{limitsGapNotUsable, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			w.setDefault(t, headlessClaudeRoute)
			return w.one(t, limitsTestLoop{name: "example-headless-only", routes: standard, control: limitsOn()})
		}},
		{limitsGapAccountHeld, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			if err := accounts.RecordProviderRestriction(filepath.Join(w.root, "accounts"), accounts.ProviderRestriction{Provider: "codex", RecordedAt: w.now.Add(-time.Hour)}); err != nil {
				t.Fatal(err)
			}
			return w.one(t, limitsTestLoop{name: "example-account-held", own: limitsTestOwn, control: limitsOn(), health: w.passed("codex-new")})
		}},
		{limitsGapTooFewReady, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-too-few", own: limitsTestOwn + "redundancy:\n  min_healthy: 2\n", control: limitsOn(), health: w.passed("codex-new")})
		}},
		{limitsGapUnconfirmed, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-unconfirmed", own: limitsTestOwn, control: limitsOn(), health: w.passed("codex-new"), state: state.File{NewThreadIntent: &state.NewThreadIntent{}}})
		}},
		{limitsGapWatched, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			l := w.one(t, limitsTestLoop{name: "example-watched", agent: limitsTestWatched, control: limitsOn()})
			if l.State != limitsStateWatched || l.List != "not_possible" || len(l.Gaps) != 1 || len(l.Triggers.Moves) != 0 || !strings.Contains(l.Summary, limitsWatchedText) {
				t.Fatalf("watched = %+v", l)
			}
			return l
		}},
		{limitsGapNotSeen, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			return w.one(t, limitsTestLoop{name: "example-print", agent: "  adapter: cursor\n  provider: cursor\n  cursor:\n    cli: CLI\n    workdir: WORKDIR\n    model: grok-example\n", control: limitsOn()})
		}},
		{limitsGapUnreadable, func(t *testing.T, w *limitsTestWorld) limitPlanLoop {
			w.add(t, limitsTestLoop{name: "example-unreadable", control: limitsOn()})
			if err := os.WriteFile(w.entries[0].ConfigPath, []byte("not: [valid"), 0o600); err != nil {
				t.Fatal(err)
			}
			return w.plan(t, false, "").Loops[0]
		}},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			l := tt.run(t, newLimitsTestWorld(t, limitsTestDefault))
			i := slices.Index(limitsCodes(l), tt.code)
			if i < 0 {
				t.Fatalf("gaps = %+v, want %s; loop %+v", l.Gaps, tt.code, l)
			}
			if g := l.Gaps[i]; g.Text == "" || g.Action.Code == "" || g.Action.Label == "" {
				t.Fatalf("gap has no sentence or no action: %+v", g)
			}
		})
	}
	tested := []string{limitsGapLanes, limitsGapNotChecking, limitsGapStaysAway}
	for _, c := range limitsCompareCases() {
		tested = append(tested, c.gap)
	}
	for _, tt := range tests {
		tested = append(tested, tt.code)
	}
	for _, code := range limitsGapCodes {
		if !slices.Contains(tested, code) {
			t.Errorf("gap %s has no test", code)
		}
	}
}

func (w *limitsTestWorld) setDefault(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.root, "routes.yaml"), []byte(strings.ReplaceAll(body, "ACCOUNT_DIR", w.acctDir)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLimitsPlanMoreLanesThanCanMove(t *testing.T) {
	five, two, seven := 5, 2, 7
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-lanes", own: limitsTestOwn, control: limitsOn(), health: w.passed("codex-new")})
	cfg := w.cfgs["example-lanes"]
	loop := func(working int, used int) []string {
		x := limitPlanFacts{entry: w.entries[0], cfg: cfg, working: &working}
		life := cfg.Loop.Limits.MaxChildSuccessors
		return limitsCodes(limitPlanLoop{Gaps: limitsGaps(x, limitPlanLoop{State: limitsStateWorking, Steps: []limitPlanStep{{Rank: 1, Kind: limitsKindNew, Ready: true, Reason: limitPlanLine{limitsReasonReady, ""}, Lanes: limitPlanStepLanes{What: "replaced", OverLife: &life, Used: &used}}}}, w.now)})
	}
	if got := loop(seven, 0); !slices.Contains(got, limitsGapLanes) {
		t.Fatalf("7 lanes with room for 5: %v", got)
	}
	if got := loop(five, 0); slices.Contains(got, limitsGapLanes) {
		t.Fatalf("5 lanes with room for 5: %v", got)
	}
	if got := loop(two, cfg.Loop.Limits.MaxChildSuccessors-1); !slices.Contains(got, limitsGapLanes) {
		t.Fatalf("2 lanes with room for 1: %v", got)
	}
}

func TestLimitsPlanSkipsWhatItAlreadyRuns(t *testing.T) {
	w := newLimitsTestWorld(t, strings.Replace(limitsTestDefault, "routes:\n", `routes:
  - id: claude-large
    provider: claude-code
    model: claude-opus-5-5
    group: claude-large
    enter: same_conversation
  - id: claude-off
    provider: claude-code
    model: claude-haiku-5-5
    group: claude-small
    enter: same_conversation
    disabled: true
`, 1))
	l := w.one(t, limitsTestLoop{name: "example-atlas", routes: "  routes: standard\n  routes_allow:\n    - new_conversation\n", control: limitsOn(), health: w.passed("claude-medium", "codex-new")})
	if len(l.Steps) != 2 || l.Steps[0].Rank != 1 || l.Steps[0].Model != "claude-sonnet-5-5" || !l.Steps[0].Next || l.Steps[0].After != "model" || l.Steps[1].After != "provider" {
		t.Fatalf("steps = %+v", l.Steps)
	}
	if len(l.Skipped) != 2 || l.Skipped[0].Code != limitsReasonCurrent || l.Skipped[1].Code != limitsReasonOff {
		t.Fatalf("skipped = %+v", l.Skipped)
	}
	if !slices.Equal(limitsCodes(l), []string{limitsGapStaysAway}) || l.List != limitsListDefault {
		t.Fatalf("list %s gaps %+v", l.List, l.Gaps)
	}
	if want := "At a Claude limit: Claude Code Sonnet 5.5 medium takes over in the same conversation. Ready; checked 20 min ago."; l.Summary != want {
		t.Fatalf("summary = %q, want %q", l.Summary, want)
	}
}

func TestLimitsPlanNamesTheLimitThatStopsItFirst(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	l := limitsTestLoop{name: "example-usage", own: limitsTestOwn, control: limitsOn(), health: w.passed("codex-new")}
	w.add(t, l)
	reset := w.now.Add(30 * time.Hour)
	past := w.now.Add(-time.Hour)
	primary := w.cfgs["example-usage"].Loop.PrimaryCandidate()
	l.health["primary"] = &health.Entry{Usage: &probe.Usage{At: w.now.Add(-5 * time.Minute), Source: probe.UsageSourceClaude, Identity: probe.UsageIdentity(primary), Windows: []probe.UsageWindow{
		{Key: "five_hour", Used: 0.9, ResetsAt: &past},
		{Key: "seven_day", Used: 0.41, ResetsAt: &reset},
		{Key: "seven_day_opus", Used: 0.83, ResetsAt: &reset},
		{Key: "seven_day_sonnet", Used: 0.99, ResetsAt: &reset},
	}}}
	if err := (&health.Registry{Candidates: l.health}).Save(w.entries[0].StateDir); err != nil {
		t.Fatal(err)
	}
	got := w.plan(t, false, "").Loops[0]
	if n := got.Now.Limits; len(n) != 2 || n[0].Scope != "account" || n[0].Next || *n[0].UsedPercent != 41 || n[1].Scope != "model" || n[1].Label != "Opus weekly" || !n[1].Next || *n[1].UsedPercent != 83 {
		t.Fatalf("limits = %+v", n)
	}
	if len(got.Steps[0].Limits) != 0 {
		t.Fatalf("unread usage must stay absent: %+v", got.Steps[0].Limits)
	}
	if err := state.SaveUsageLimit(w.entries[0].StateDir, &state.UsageLimit{Target: state.Primary, ResetsAt: reset, ObservedAt: w.now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	got = w.plan(t, false, "").Loops[0]
	if n := got.Now.Limits; got.State != limitsStateLimit || !n[0].Reached || !n[0].Next || n[0].UsedPercent != nil || n[1].Next || n[2].Next {
		t.Fatalf("state %s limits = %+v", got.State, n)
	}
}

func limitsFixtureWorld(t *testing.T) *limitsTestWorld {
	t.Helper()
	w := newLimitsTestWorld(t, limitsTestDefault)
	standard := "  routes: standard\n  routes_allow:\n    - new_conversation\n"
	reset, soon := w.now.Add(52*time.Hour), w.now.Add(3*time.Hour)
	atlas := limitsTestLoop{name: "example-atlas", routes: standard, control: limitsOn(), health: w.passed("claude-medium", "codex-new"), extra: "  switch_back: {enabled: true}\n"}
	w.add(t, atlas)
	atlas.health["primary"] = &health.Entry{Usage: &probe.Usage{At: w.now.Add(-6 * time.Minute), Source: probe.UsageSourceClaude, Identity: probe.UsageIdentity(w.cfgs["example-atlas"].Loop.PrimaryCandidate()), Windows: []probe.UsageWindow{
		{Key: "five_hour", Used: 0.35, ResetsAt: &soon}, {Key: "seven_day", Used: 0.41, ResetsAt: &reset}, {Key: "seven_day_opus", Used: 0.83, ResetsAt: &reset}}}}
	if err := (&health.Registry{Candidates: atlas.health}).Save(w.entries[0].StateDir); err != nil {
		t.Fatal(err)
	}
	if err := incident.Append(w.entries[0].StateDir, incident.Record{Kind: "retarget", CheckStartedAt: w.now.Add(-30 * time.Hour), TargetKey: limitsTargetKey("claude-medium"), TargetKeyAfter: limitsTargetKey(state.Primary)}); err != nil {
		t.Fatal(err)
	}
	w.add(t, limitsTestLoop{name: "example-borealis", own: limitsTestOwn, control: limitsOn(), state: state.File{LastState: "idle"}, health: w.passed("codex-new")})
	w.add(t, limitsTestLoop{name: "example-cedar", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-delta", own: limitsTestOwn, control: limitsOn(), state: state.File{LastState: "idle"}})
	w.add(t, limitsTestLoop{name: "example-ember", routes: standard, control: control.File{Enabled: true, AwaitingUser: true, Note: "Choose the fictional release date"}, health: w.passed("claude-medium", "codex-new")})
	w.add(t, limitsTestLoop{name: "example-fjord", own: limitsTestOwn, control: control.File{Enabled: true, Paused: true}, health: map[string]*health.Entry{"codex-new": w.checked(-time.Hour, false, "rate_limit")}})
	w.add(t, limitsTestLoop{name: "example-grove", own: limitsTestOwn, control: control.File{Enabled: true, Completed: true}})
	w.add(t, limitsTestLoop{name: "example-harbor", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn(), health: w.passed("claude-medium", "codex-headless"), extra: "  switch_back: {enabled: false}\n"})
	w.add(t, limitsTestLoop{name: "example-inlet", own: limitsTestMixed, control: limitsOn(), health: w.passed("codex-headless")})
	w.add(t, limitsTestLoop{name: "example-juniper", agent: limitsTestWatched, control: limitsOn()})
	for i, name := range []string{"example-atlas", "example-harbor"} {
		if err := state.SaveLoopRole(w.stateDir(name), state.LoopRole{Role: state.RoleCoordinator, Project: "example", Number: i + 1}, w.now); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.SaveLoopRole(w.stateDir("example-cedar"), state.LoopRole{Role: state.RoleTask}, w.now); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveUsageLimit(w.entries[3].StateDir, &state.UsageLimit{Target: state.Primary, ResetsAt: soon, ObservedAt: w.now.Add(-10 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	return w
}

var limitsFixturePath = filepath.Join("..", "..", "docs", "examples", "limits-plan.json")

func TestLimitsPlanShowsTheRoleBehindALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a symbolic link")
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
	dir := w.stateDir("example-atlas")
	if err := state.SaveLoopRole(dir, state.LoopRole{Role: state.RoleTask}, w.now); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(w.root, "link")
	if err := os.Symlink(filepath.Dir(dir), link); err != nil {
		t.Fatal(err)
	}
	path := w.entries[0].ConfigPath
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	next := bytes.ReplaceAll(raw, []byte("state_dir: "+dir), []byte("state_dir: "+filepath.Join(link, filepath.Base(dir))))
	if bytes.Equal(next, raw) {
		t.Fatalf("no state folder in %s", raw)
	}
	if err := os.WriteFile(path, next, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := w.plan(t, true, "example-atlas").Loops[0].Role; got != "other" {
		t.Fatalf("role = %q", got)
	}
}

func TestLimitsPlanFixture(t *testing.T) {
	w := limitsFixtureWorld(t)
	raw, err := json.MarshalIndent(w.plan(t, true, ""), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if bytes.Contains(raw, []byte(w.root)) {
		t.Fatal("the record names a path")
	}
	if os.Getenv("LOOPTENDER_UPDATE_LIMITS_PLAN") == "1" {
		if err := os.WriteFile(limitsFixturePath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(limitsFixturePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), raw) {
		t.Fatalf("docs/examples/limits-plan.json is out of date; regenerate it with LOOPTENDER_UPDATE_LIMITS_PLAN=1 go test ./cmd/looptender -run TestLimitsPlanFixture\n%s", raw)
	}
	for _, name := range []string{"example-atlas", "example-borealis", "example-cedar", "example-delta", "example-ember", "example-fjord", "example-harbor", "example-inlet", "example-juniper"} {
		p := w.plan(t, false, name)
		p.Loops[0].Summary = strings.TrimSpace(p.Loops[0].Summary)
		limitsMatchesSchema(t, p)
	}
	limitsMatchesSchema(t, w.plan(t, true, ""))
	limitsMatchesSchema(t, w.plan(t, true, "example-grove"))
}

func limitsMatchesSchema(t *testing.T, p limitsPlan) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "limits-plan-v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema, value map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	if err := json.Unmarshal(b, &value); err != nil {
		t.Fatal(err)
	}
	studio, err := contract.LoadLimitsPlan()
	if err != nil {
		t.Fatal(err)
	}
	if err := studio.Validate("limitsPlan", b); err != nil {
		t.Errorf("pinned Studio limits plan: %v", err)
	}
	for _, problem := range limitsSchemaProblems(schema, schema, value, "$") {
		t.Error(problem)
	}
}

func limitsSchemaProblems(root, s map[string]any, v any, at string) []string {
	if ref, ok := s["$ref"].(string); ok {
		def, ok := root["$defs"].(map[string]any)[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		if !ok {
			return []string{at + ": no definition " + ref}
		}
		return limitsSchemaProblems(root, def, v, at)
	}
	var out []string
	if c, ok := s["const"]; ok && c != v {
		out = append(out, fmt.Sprintf("%s: %v is not %v", at, v, c))
	}
	if list, ok := s["enum"].([]any); ok && !slices.Contains(list, v) {
		out = append(out, fmt.Sprintf("%s: %v is not in %v", at, v, list))
	}
	kind, _ := s["type"].(string)
	known := true
	switch kind {
	case "string":
		_, known = v.(string)
	case "boolean":
		_, known = v.(bool)
	case "integer":
		n, ok := v.(float64)
		known = ok && n == float64(int64(n))
	case "array":
		list, ok := v.([]any)
		known = ok
		for i, x := range list {
			out = append(out, limitsSchemaProblems(root, s["items"].(map[string]any), x, fmt.Sprintf("%s[%d]", at, i))...)
		}
	case "object":
		m, ok := v.(map[string]any)
		known = ok
		props, _ := s["properties"].(map[string]any)
		required, _ := s["required"].([]any)
		for _, name := range required {
			if _, ok := m[name.(string)]; !ok {
				out = append(out, at+": missing "+name.(string))
			}
		}
		for name, x := range m {
			p, ok := props[name].(map[string]any)
			if !ok {
				out = append(out, at+": unlisted "+name)
				continue
			}
			out = append(out, limitsSchemaProblems(root, p, x, at+"."+name)...)
		}
	}
	if !known {
		out = append(out, fmt.Sprintf("%s: %T is not %s", at, v, kind))
	}
	return out
}

func TestLimitsPlanSchemaListsEveryCode(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "limits-plan-v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Defs struct {
			GapCode struct{ Enum []string } `json:"gapCode"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	want, got := slices.Clone(limitsGapCodes), slices.Clone(s.Defs.GapCode.Enum)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Fatalf("schema gap codes %v, want %v", got, want)
	}
}

func TestLimitsPlanKeepsIdentifiersBack(t *testing.T) {
	w := limitsFixtureWorld(t)
	bare, _ := json.Marshal(w.plan(t, false, ""))
	full, _ := json.Marshal(w.plan(t, true, ""))
	for _, private := range []string{`"codex-new"`, "Choose the fictional release date", `"revision"`, `"routeId"`} {
		if !bytes.Contains(full, []byte(private)) {
			t.Errorf("the local record with identifiers has no %s", private)
		}
		if bytes.Contains(bare, []byte(private)) {
			t.Errorf("the record without identifiers has %s", private)
		}
	}
	for _, raw := range [][]byte{bare, full} {
		if bytes.Contains(raw, []byte("thr_")) || bytes.Contains(raw, []byte(w.root)) {
			t.Error("the record names a thread or a path")
		}
	}
}

func TestLimitsCommand(t *testing.T) {
	w := limitsFixtureWorld(t)
	previous := limitsClock
	limitsClock = func() time.Time { return w.now }
	t.Cleanup(func() { limitsClock = previous })
	call := func(args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := limitsCommand(env{context.Background(), &out, &errs}, args)
		return code, out.String(), errs.String()
	}
	code, out, errs := call("plan", "--directory", w.registry)
	if code != exitOK || errs != "" {
		t.Fatalf("limits plan = %d %s", code, errs)
	}
	for _, want := range []string{"example-atlas", "Fallbacks (the default ones):", "1. Claude Code Sonnet 5.5 medium · BB thread · same conversation: ready", "2. Codex GPT-5.3-Codex medium", "No fallbacks are set up", "To fix: Resume it in Studio", "Run: looptender fallbacks add --loop example-cedar", "Not listed: 1 completed."} {
		if !strings.Contains(out, want) {
			t.Errorf("text has no %q\n%s", want, out)
		}
	}
	prose := regexp.MustCompile(`Run: .*`).ReplaceAllString(out, "")
	for _, word := range []string{"handoff", "candidate", "quota group", "failover", "thr_"} {
		if strings.Contains(strings.ReplaceAll(prose, "errors.failover_on", ""), word) {
			t.Errorf("text says %q\n%s", word, prose)
		}
	}
	code, out, _ = call("plan", "--loop", "example-harbor", "--directory", w.registry)
	for _, want := range []string{"runs in: Claude Code, headless", "It works in a session of its own, starting from a brief.", "It does not move on:", "A refusal, a policy block or an account restriction", "A limit that comes with no reset time, when no step is ready"} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Errorf("one loop's text has no %q\n%s", want, out)
		}
	}
	code, out, _ = call("plan", "--loop", "example-grove", "--json", "--directory", w.registry)
	var p limitsPlan
	if code != exitOK || json.Unmarshal([]byte(out), &p) != nil || len(p.Loops) != 1 || p.Loops[0].State != limitsStateDone || p.Identifiers {
		t.Fatalf("one completed loop = %d %s", code, out)
	}
	if code, _, _ = call("plan", "--loop", "example-absent", "--directory", w.registry); code != exitUsage {
		t.Fatalf("an unknown loop = %d", code)
	}
	for _, args := range [][]string{{}, {"check"}, {"plan", "extra"}, {"plan", "--unknown"}} {
		if code, _, errs = call(args...); code != exitUsage || !strings.Contains(errs, "usage: looptender limits plan") {
			t.Errorf("%v = %d %s", args, code, errs)
		}
	}
}

func TestStudioLimitsPlan(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	var bare, full limitsPlan
	if err := json.Unmarshal(w.mustGet(t, studioLimitsPlanPath), &bare); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(w.mustGet(t, studioLimitsPlanPath+"?identifiers=1"), &full); err != nil {
		t.Fatal(err)
	}
	if bare.Identifiers || !full.Identifiers || len(bare.Loops) == 0 {
		t.Fatalf("identifiers %v %v, %d loops", bare.Identifiers, full.Identifiers, len(bare.Loops))
	}
	limitsMatchesSchema(t, bare)
	limitsMatchesSchema(t, full)
	for _, l := range bare.Loops {
		if l.Note != "" || l.Project != "" || l.Now != nil && (l.Now.RouteID != "" || l.Now.AccountHandle != "") {
			t.Fatalf("identifiers without being asked: %+v", l)
		}
	}
}

func TestRemoteLimitsPlanNeverGivesIdentifiers(t *testing.T) {
	h := newRemoteHarness(t)
	world := limitsFixtureWorld(t)
	h.rs.studio.reader.directory, h.rs.studio.reader.accountsDir = world.registry, filepath.Join(world.root, "accounts")
	if w := h.do(http.MethodGet, "/"+studioLimitsPlanPath, nil, nil); w.Code == http.StatusOK {
		t.Fatalf("served before sign-in: %d", w.Code)
	}
	h.pairAndSignIn()
	w := h.do(http.MethodGet, "/"+studioLimitsPlanPath+"?identifiers=1", nil, nil)
	var p limitsPlan
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.SchemaVersion != limitsPlanSchemaVersion {
		t.Fatalf("remote limits plan = %d %s", w.Code, w.Body)
	}
	if p.Identifiers || len(p.Loops) == 0 {
		t.Fatalf("identifiers %v, %d loops", p.Identifiers, len(p.Loops))
	}
	for _, private := range []string{`"codex-new"`, "Choose the fictional release date", `"revision"`, `"routeId"`, "thr_", world.root} {
		if strings.Contains(w.Body.String(), private) {
			t.Errorf("a remote read was given %s", private)
		}
	}
}

func TestLimitsPlanHeadless(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	t.Setenv("PATH", t.TempDir())
	l := w.one(t, limitsTestLoop{name: "example-harbor", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn(), health: w.passed("claude-medium", "codex-headless")})
	if l.RunsIn.Code != "claude_headless" || len(l.Steps) != 2 || !slices.Equal(limitsCodes(l), []string{limitsGapStaysAway}) || l.Caps != nil {
		t.Fatalf("headless = %+v", l)
	}
	first, second := l.Steps[0], l.Steps[1]
	if first.Kind != limitsKindHeadless || first.After != "model" || !first.Next || second.RunsIn.Code != "codex_headless" || second.After != "provider" || first.Permission != "acceptEdits" || second.Permission != "" {
		t.Fatalf("steps = %+v", l.Steps)
	}
	raw, _ := json.Marshal(l)
	if strings.Contains(string(raw), "BB") {
		t.Fatalf("a headless loop's record speaks of BB: %s", raw)
	}
	if strings.Contains(l.Summary, "same conversation") || !strings.Contains(l.Summary, "a session of its own") {
		t.Fatalf("summary = %q", l.Summary)
	}
}

func TestLimitsPlanSaysWhichStepsAreSkipped(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	l := w.one(t, limitsTestLoop{name: "example-inlet", own: limitsTestMixed, control: limitsOn(), health: w.passed("codex-headless")})
	if want := "At a Claude limit: step 1 is skipped (never checked), and Codex GPT-5.3-Codex takes over in a session of its own, starting from a brief. Ready; checked 20 min ago."; l.Summary != want {
		t.Fatalf("summary = %q, want %q", l.Summary, want)
	}
	if first, second := l.Steps[0], l.Steps[1]; first.EffortText != "medium" || second.Effort != "" || second.EffortText != "its default effort" {
		t.Fatalf("efforts = %+v", l.Steps)
	}
	for _, code := range []string{limitsGapNeverChecked, limitsGapCheckFailed, limitsGapCheckOld, limitsGapAccountHeld, limitsGapCapSpent, limitsReasonSpacing} {
		if limitsPassedOverWhy[code] == "" {
			t.Errorf("no words for a step skipped as %s", code)
		}
	}
}

func TestLimitsPlacesCoverEveryAdapter(t *testing.T) {
	for _, a := range capability.Adapters {
		p, ok := limitsPlaces[a.ID]
		if !ok || p.Code == "" || p.Text == "" || p.said == "" {
			t.Errorf("adapter %s has no place", a.ID)
		}
	}
	for adapter, want := range map[string][2]string{"claude": {limitsAbilityYes, limitsAbilityYes}, "codex": {limitsAbilityYes, limitsAbilityYes}, "acp": {limitsAbilitySometimes, limitsAbilitySometimes}, "sessionpipe": {limitsAbilityNo, limitsAbilityNo}, "cursor": {limitsAbilityNo, limitsAbilityNo}} {
		got := limitsAbilitiesOf(config.Agent{Adapter: adapter})
		if got.SeesLimit != want[0] || got.SaysReset != want[1] {
			t.Errorf("%s = %+v, want %v", adapter, got, want)
		}
	}
}

func TestObservedLoopSeesALimitOnlyWithALimitsFile(t *testing.T) {
	for file, want := range map[string]string{"": limitsAbilityNo, "limits.jsonl": limitsAbilitySometimes} {
		got := limitsAbilitiesOf(config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{LimitsFile: file}})
		if got.SeesLimit != want || got.SaysReset != want || got.MovesAway != limitsAbilityNo {
			t.Errorf("limits_file %q: %+v, want limit and reset %s and no move", file, got, want)
		}
	}
}

func TestAskReadsTheLimitsPlanWithoutIdentifiers(t *testing.T) {
	w := limitsFixtureWorld(t)
	r := studioAskReader{api: &studioAPI{reader: &dockReader{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), staleAfter: defaultStaleAfter}}}
	raw, err := r.LimitsPlan(context.Background())
	var p limitsPlan
	if err != nil || json.Unmarshal(raw, &p) != nil || p.Identifiers || len(p.Loops) != 9 {
		t.Fatalf("Ask's record = %v %s", err, raw)
	}
	for _, private := range []string{`"codex-new"`, "Choose the fictional release date", "thr_", w.root} {
		if bytes.Contains(raw, []byte(private)) {
			t.Errorf("Ask was given %s", private)
		}
	}
}
