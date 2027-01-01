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

func TestProviderLaneUsesCurrentCoordinatorOrderWithoutStarting(t *testing.T) {
	checkProviderStep(t, "blocked")
}

func TestProviderLaneNeedsItsOwnLimitAfterALimitAnswer(t *testing.T) {
	checkProviderStep(t, "answered")
}

func TestProviderLaneRespectsSavedHolds(t *testing.T) {
	for _, when := range []string{"before", "during"} {
		for _, hold := range []string{"stop", "pause", "unreadable"} {
			t.Run(when+"/"+hold, func(t *testing.T) {
				checkProviderStep(t, when+" "+hold)
			})
		}
	}
}

func TestProviderLaneStartsOnceFromTheCurrentList(t *testing.T) {
	for _, why := range []string{"ready", "changed", "login", "paused", "lane stop", "other lane"} {
		t.Run(why, func(t *testing.T) { checkProviderStep(t, why) })
	}
}

func checkProviderStep(t *testing.T, why string) {
	prior := LaneStartAdmitted
	t.Cleanup(func() { LaneStartAdmitted = prior })
	LaneStartAdmitted = func() bool { return true }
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
	deps := nativelane.Deps{Now: func() time.Time { return now.Add(-time.Hour) }, Git: func(_ context.Context, _ string, args ...string) error {
		work := args[len(args)-2]
		if err := os.Mkdir(work, 0700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(work, ".git"), []byte("gitdir: "+filepath.Join(dir, "git-example")), 0600)
	}, Start: func(_ context.Context, _ config.Agent, path, _ string) error {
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
		f, _, err := nativelane.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		plan, ok := x.planProviderStep(f, lane, state.Primary, obs, 0, nil)
		if ok != (want != "") || plan.Pending.To != want {
			t.Fatalf("picked %q want %q", plan.Pending.To, want)
		}
	}
	check("second")
	if why == "answered" {
		unknown := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Unfamiliar: decide.UnfamiliarError{Code: "example_error"}}
		answer := state.LimitAnswer{Question: "example", Target: state.Primary, Model: x.loop.Agent.Model(), Account: accountKey(x.loop.Agent), Turn: errorTurnKey(unknown.ErrorTurn), Error: errorSaid(unknown), At: now}
		if err := state.SaveLimitAnswer(dir, answer); err != nil {
			t.Fatal(err)
		}
		obs = x.answeredLimit(state.Primary, unknown)
		if !x.limitAnswered || obs.ErrorClass != decide.ErrRateLimit {
			t.Fatal("answer was not applied")
		}
		check("second")
		result := `{"type":"result","subtype":"error_during_execution","is_error":true,"api_error":"example_error","session_id":"00000000-0000-4000-8000-000000000001"}`
		if err := os.WriteFile(filepath.Join(nativelane.TurnDir(dir, lane.ID), "stdout"), []byte(result), 0600); err != nil {
			t.Fatal(err)
		}
		check("")
		return
	}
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
	if why != "blocked" {
		x.st.ExactCut = nil
		attempts := 0
		first := x.fb.Candidates[0]
		when, hold, _ := strings.Cut(why, " ")
		before := when == "before"
		if before || when == "during" {
			x.opts.SavedHold = func(f *control.File) error {
				if !before && attempts == 0 {
					return nil
				}
				switch hold {
				case "stop":
					f.Stop = true
				case "pause":
					f.Paused = true
				case "unreadable":
					return os.ErrPermission
				}
				return nil
			}
			if before {
				check("")
			}
		}
		start := func(_ context.Context, a config.Agent, path, prompt string, guard func() bool) error {
			attempts++
			if a.Model() != first.Model() || path == nativelane.TurnDir(dir, lane.ID) {
				t.Fatal("wrong step")
			}
			switch why {
			case "changed":
				x.fb.Candidates[0].Disabled = true
			case "login":
				if err := state.SaveUsageLimit(dir, &state.UsageLimit{Provider: "codex", Target: first.ID, MoveLogin: nativelane.MoveLogin(a), Window: decide.LimitWindow{Key: "five_hour"}, ResetsAt: now.Add(time.Hour)}); err != nil {
					t.Fatal(err)
				}
			case "paused":
				if err := control.Save(dir, control.File{Enabled: true, Paused: true}); err != nil {
					t.Fatal(err)
				}
			case "lane stop":
				if err := os.WriteFile(filepath.Join(nativelane.TurnDir(dir, lane.ID), "stop-request.json"), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			case "other lane":
				other := nativelane.Lane{ID: "notes", Loop: r.Loop, Route: first.ID, Adapter: "codex", MoveLogin: nativelane.MoveLogin(a), State: nativelane.Running, SpawnedAt: now.Add(-25 * time.Hour)}
				f, _, err := nativelane.Load(dir)
				if err != nil {
					t.Fatal(err)
				}
				f.MaxActive = 2
				f.Lanes = append(f.Lanes, other)
				raw, err := json.Marshal(f)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, nativelane.RecordFile), raw, 0600); err != nil {
					t.Fatal(err)
				}
				otherTurn := nativelane.TurnDir(dir, other.ID)
				if err := os.MkdirAll(otherTurn, 0700); err != nil {
					t.Fatal(err)
				}
				for name, body := range map[string]string{"run.json": `{"startedAt":"2030-01-03T11:59:00Z"}`, "exit": "1", "stdout": `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-000000000009"}
{"type":"turn.failed","error":{"code":"usage_limit_reached"}}`} {
					if err := os.WriteFile(filepath.Join(otherTurn, name), []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !guard() {
				return nativelane.ErrMoveHeld
			}
			starts++
			return nil
		}
		expected := nativelane.Unknown
		if why == "ready" {
			expected = nativelane.Running
		}
		for range 2 {
			x.moveNativeLanesWith(obs, state.Primary, decide.Decision{Action: decide.Wake}, true, nil, start)
		}
		stored, _, err := nativelane.Load(dir)
		if before {
			if err != nil || attempts != 0 || starts != 1 || len(stored.Lanes[0].Moves) != 0 {
				t.Fatal(err, attempts, starts, stored.Lanes)
			}
			return
		}
		if err != nil || attempts != 1 || (starts == 2) != (why == "ready") || stored.Lanes[0].State != expected || len(stored.Lanes[0].Moves) != 1 {
			t.Fatal(err, attempts, starts, stored.Lanes)
		}
		if _, open := x.limitedLaneModels(stored, nil, lane); open {
			t.Fatal("lost the original login limit")
		}
		return
	}
	if err := state.SaveUsageLimit(dir, &state.UsageLimit{Provider: "codex", Target: "second", MoveLogin: nativelane.MoveLogin(x.fb.Candidates[0].Agent), Window: decide.LimitWindow{Key: "five_hour"}, ResetsAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	check("")
	x.moveNativeLanes(obs, state.Primary, decide.Decision{Action: decide.Wake}, true, func(context.Context, nativelane.MovePlan, string, func() bool) error { starts++; return nil })
	if starts != 1 {
		t.Fatal("started another session")
	}
}
