package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestNativeLaneUsesCoordinatorOrderAndSkipsLimitedModels(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	x := tick{now: now, fb: &config.Fallbacks{}, reg: &health.Registry{Candidates: map[string]*health.Entry{}}}
	x.cfg = &config.Config{FallbackSet: x.fb}
	x.ctl.Enabled = true
	x.loop.Errors.FailoverOn = []string{"rate_limit"}
	x.loop.Errors.MaxReprompts = 3
	x.loop.SwitchBack.RetryEvery.Duration = time.Hour
	agent := func(model string) config.Agent {
		return config.Agent{Adapter: "claude", Claude: &config.Claude{Model: model}}
	}
	x.loop.Agent = agent("first")
	for _, id := range []string{"second", "third", "fourth"} {
		x.fb.Candidates = append(x.fb.Candidates, config.Candidate{ID: id, Agent: agent(id)})
		x.reg.Record(id, probe.Result{OK: true, At: now})
	}
	x.st.ExactCut = map[string]int{"second": 1}
	lane := nativelane.Lane{Route: state.Primary}
	check := func(want string, limited []string) {
		t.Helper()
		got, ok := x.nativeLaneStep(lane, state.Primary, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}, limited)
		if got.ID != want || ok != (want != "") {
			t.Fatalf("got %q %t, want %q", got.ID, ok, want)
		}
	}
	summary := health.Evaluate(x.fb, x.reg, now, state.Primary, "")
	if id := x.firstUnskipped(state.Primary, summary, string(decide.ErrRateLimit)); id != "third" {
		t.Fatalf("coordinator picked %q", id)
	}
	check("third", nil)
	if step, ok := x.nativeLaneStep(lane, "third", decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}, nil); !ok || step.ID != "fourth" {
		t.Errorf("coordinator limit: %q", step.ID)
	}
	f := nativelane.File{Lanes: []nativelane.Lane{{Route: "third", Limit: &nativelane.Limit{}, SettledAt: &now}}}
	limited, ok := x.limitedLaneModels(f, []state.UsageLimit{{Target: "fourth", ResetsAt: now.Add(time.Hour)}})
	if !ok {
		t.Fatal("model limit held whole login")
	}
	check("second", limited)
	f.Lanes[0].Moves = []nativelane.Move{{FromModel: "second", At: now}}
	limited, _ = x.limitedLaneModels(f, nil)
	check("fourth", limited)
	f.Lanes[0].Limit.AllModels = true
	if _, ok := x.limitedLaneModels(f, nil); ok {
		t.Fatal("login limit ignored")
	}
	lane.Route = "third"
	check("fourth", nil)
	lane.Route = "unlisted"
	check("", nil)
	lane.Route = state.Primary
	listed := *x.fb
	listed.Candidates = x.fb.Candidates[:1]
	x.cfg.FallbackSet = &listed
	check("second", nil)
	lane.Route = "third"
	check("", nil)
	lane.Route = state.Primary
	x.cfg.FallbackSet = x.fb
	x.ctl.Paused = true
	check("", nil)
}

func TestNativeMoveReplacesDisabledPendingStepAtCoordinatorLimit(t *testing.T) {
	prior, ceiling := LaneStartAdmitted, config.EffortCeilingPath
	defer func() { LaneStartAdmitted, config.EffortCeilingPath = prior, ceiling }()
	LaneStartAdmitted = func() bool { return true }
	config.EffortCeilingPath = func() (string, error) { return "", nil }
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	ctx := context.Background()
	x := tick{ctx: ctx, now: now, deadline: now.Add(time.Minute), fb: &config.Fallbacks{}, reg: &health.Registry{Candidates: map[string]*health.Entry{}}}
	x.opts.Clock = func() time.Time { return now }
	x.loop.Name, x.loop.StateDir = "example", dir
	x.loop.Errors.FailoverOn = []string{"rate_limit"}
	x.loop.Errors.MaxReprompts = 3
	x.loop.SwitchBack.RetryEvery.Duration = time.Hour
	x.ctl.Enabled = true
	if err := control.Save(dir, x.ctl); err != nil {
		t.Fatal(err)
	}
	if err := nativelane.Enable(dir, 1, 2, "claude-code"); err != nil {
		t.Fatal(err)
	}
	agent := func(model string) config.Agent {
		return config.Agent{Adapter: "claude", Group: model, Claude: &config.Claude{CLI: "/example/bin/claude", Model: model, Effort: "medium", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/example/login"}}}
	}
	x.loop.Agent = agent("first")
	for _, id := range []string{"second", "third"} {
		x.fb.Candidates = append(x.fb.Candidates, config.Candidate{ID: id, Lanes: config.LanesSame, Agent: agent(id)})
		x.reg.Record(id, probe.Result{OK: true, At: now})
	}
	x.cfg = &config.Config{Loop: x.loop, FallbackSet: x.fb}
	req := nativelane.Request{StateDir: dir, Loop: "example", ID: "docs", Route: state.Primary, Agent: x.loop.Agent, MoveRoutes: x.fb, Repo: t.TempDir(), Branch: "example-docs", Base: "main", PromptText: "Check the example."}
	_, err := nativelane.Spawn(ctx, req, nativelane.Deps{Now: func() time.Time { return now.Add(-time.Hour) }, Git: func(context.Context, string, ...string) error { return nil }, Start: func(_ context.Context, _ config.Agent, path, _ string) error {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		for name, body := range map[string]string{
			"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "exit": "0", "session": "00000000-0000-4000-8000-000000000001",
			"stdout": `{"type":"result","subtype":"error_during_execution","api_error_status":429,"is_error":true,"session_id":"00000000-0000-4000-8000-000000000001"}`,
		} {
			if err := os.WriteFile(filepath.Join(path, name), []byte(body), 0600); err != nil {
				return err
			}
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nativelane.Settle(ctx, dir, nativelane.RouteResolver(x.cfg), now, true); err != nil {
		t.Fatal(err)
	}
	f, _, err := nativelane.Load(dir)
	if err != nil || f.Lanes[0].Limit == nil {
		t.Fatalf("limited lane %+v %v", f, err)
	}
	f.Lanes[0].PendingMove = &nativelane.PendingMove{Turn: f.Lanes[0].Limit.Turn, To: "second", Settings: strings.Repeat("a", 64)}
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, nativelane.RecordFile), data, 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot")
	if err := os.Rename(dir, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dir, os.DirFS(snapshot)); err != nil {
		t.Fatal(err)
	}
	x.fb.Candidates[0].Disabled = true
	obs := x.observeNativeLanes(ctx, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit})
	starts := 0
	obs = x.moveNativeLanes(obs, state.Primary, decide.Decision{Action: decide.Handoff}, true, func(_ context.Context, p nativelane.MovePlan, _ string, allowed func() bool) error {
		if p.Lane.Route != "third" || !allowed() {
			t.Fatal("wrong or blocked step")
		}
		starts++
		return nil
	})
	if starts != 1 || obs.ActiveChildren != 1 || len(x.nativeLanes.Unannounced) != 0 {
		t.Fatalf("starts %d obs %+v lanes %+v", starts, obs, x.nativeLanes)
	}
	f, _, err = nativelane.Load(dir)
	if err != nil || f.Lanes[0].PendingMove != nil || len(f.Lanes[0].Moves) != 1 || f.Lanes[0].State != nativelane.Running {
		t.Fatalf("move %+v %v", f, err)
	}
}
