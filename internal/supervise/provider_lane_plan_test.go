package supervise

import (
	"context"
	"os"
	"path/filepath"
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

func TestProviderLaneUsesCurrentCoordinatorOrderWithoutStarting(t *testing.T) {
	clearLoginOverrides(t)
	ceiling := config.EffortCeilingPath
	t.Cleanup(func() { config.EffortCeilingPath = ceiling })
	config.EffortCeilingPath = func() (string, error) { return "", nil }
	dir := t.TempDir()
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	x := tick{now: now, ctx: t.Context(), res: &Result{}, deadline: now.Add(time.Minute), reg: &health.Registry{Candidates: map[string]*health.Entry{}}}
	x.opts.Clock = func() time.Time { return now }
	x.loop.StateDir, x.loop.Name = dir, "example"
	x.loop.Errors.FailoverOn = []string{"rate_limit"}
	x.loop.SwitchBack.RetryEvery.Duration = time.Hour
	x.loop.Errors.MaxReprompts = 3
	x.loop.Agent = config.Agent{Adapter: "claude", Provider: "claude-code", Group: "first", Claude: &config.Claude{CLI: "/example/bin/claude", Model: "example-first", PermissionMode: "acceptEdits", Effort: "low", Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(dir, "source")}}}
	x.fb = &config.Fallbacks{}
	for _, id := range []string{"second", "third"} {
		a := config.Agent{Adapter: "codex", Provider: "codex", Group: id, Codex: &config.Codex{CLI: "/example/bin/codex", Model: "example-" + id, RouteEffort: "high", Sandbox: config.CodexWorkspaceWrite, Env: map[string]string{"CODEX_HOME": filepath.Join(dir, "destination")}}}
		x.fb.Candidates = append(x.fb.Candidates, config.Candidate{ID: id, Agent: a, Lanes: config.LanesNewProvider})
		x.reg.Record(id, probe.Result{OK: true, At: now})
	}
	x.cfg = &config.Config{Loop: x.loop, FallbackSet: x.fb}
	x.ctl.Enabled = true
	if err := control.Save(dir, x.ctl); err != nil {
		t.Fatal(err)
	}
	if err := nativelane.Enable(dir, 1, 2, "claude-code"); err != nil {
		t.Fatal(err)
	}
	r := nativelane.Request{StateDir: dir, Loop: x.loop.Name, ID: "docs", Route: state.Primary, Agent: x.loop.Agent, MoveRoutes: x.fb, Repo: t.TempDir(), Branch: "example-docs", Base: "main", PromptText: "Check the example."}
	starts := 0
	deps := nativelane.Deps{Now: func() time.Time { return now.Add(-time.Hour) }, Git: func(context.Context, string, ...string) error { return nil }, Start: func(_ context.Context, _ config.Agent, path, _ string) error {
		starts++
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		for name, body := range map[string]string{"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "exit": "1", "session": "00000000-0000-4000-8000-000000000001", "stdout": `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"api_error":"usage_limit_reached","session_id":"00000000-0000-4000-8000-000000000001"}`} {
			if err := os.WriteFile(filepath.Join(path, name), []byte(body), 0600); err != nil {
				return err
			}
		}
		return nil
	}}
	if _, err := nativelane.Spawn(t.Context(), r, deps); err != nil {
		t.Fatal(err)
	}
	obs := x.observeNativeLanes(t.Context(), decide.Observation{State: decide.Idle})
	if len(x.nativeLanes.Unannounced) != 1 {
		t.Fatal("missing failed lane")
	}
	lane := x.nativeLanes.Unannounced[0]
	check := func(want string) {
		t.Helper()
		plan, ok := x.providerLanePlan(lane, state.Primary, obs, 0)
		if ok != (want != "") || plan.Pending.To != want {
			t.Fatalf("picked %q want %q", plan.Pending.To, want)
		}
	}
	check("second")
	x.fb.Candidates[0].Lanes = config.LanesStay
	check("")
	x.fb.Candidates[0].Disabled = true
	check("third")
	x.fb.Candidates[0].Disabled = false
	x.fb.Candidates[0].Lanes = config.LanesNewProvider
	x.st.ExactCut = map[string]int{"second": 1}
	check("third")
	x.fb.Candidates[1].Group = "first"
	check("second")
	x.fb.Candidates[1].Group = "third"
	if err := state.SaveUsageLimit(dir, &state.UsageLimit{Provider: "codex", Target: "second", MoveLogin: nativelane.MoveLogin(x.fb.Candidates[0].Agent), Window: decide.LimitWindow{Key: "five_hour"}, ResetsAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	check("")
	x.moveNativeLanes(obs, state.Primary, decide.Decision{Action: decide.Wake}, true, func(context.Context, nativelane.MovePlan, string, func() bool) error { starts++; return nil })
	if starts != 1 {
		t.Fatal("started another session")
	}
}
