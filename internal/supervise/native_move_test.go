package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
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
		got, ok := x.nativeLaneStep(lane, state.Primary, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, LimitWindow: decide.LimitWindow{Key: "seven_day_first"}}, limited)
		if got.ID != want || ok != (want != "") {
			t.Fatalf("got %q %t, want %q", got.ID, ok, want)
		}
	}
	summary := health.Evaluate(x.fb, x.reg, now, state.Primary, "")
	if id := x.firstUnskipped(state.Primary, summary, string(decide.ErrRateLimit)); id != "third" {
		t.Fatalf("coordinator picked %q", id)
	}
	check("third", nil)
	if _, ok := x.nativeLaneStep(lane, state.Primary, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}, nil); ok {
		t.Error("Claude coordinator with no window allowed a move")
	}
	if step, ok := x.nativeLaneStep(lane, "third", decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, LimitWindow: decide.LimitWindow{Key: "seven_day_first"}}, nil); !ok || step.ID != "fourth" {
		t.Errorf("coordinator limit: %q", step.ID)
	}
	f := nativelane.File{Lanes: []nativelane.Lane{{Route: "third", Limit: &nativelane.Limit{}, SettledAt: &now}}}
	limited, ok := x.limitedLaneModels(f, []state.UsageLimit{{Target: "fourth", MoveModel: "fourth", Window: decide.LimitWindow{Key: "seven_day_fourth"}, ResetsAt: now.Add(time.Hour)}})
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
	for _, scenario := range []string{"ordinary", "lower", "unreadable", "busy", "other login", "old lane", "fast failure", "two ready", "codex fast", "codex ready", "home", "endpoint"} {
		t.Run(scenario, func(t *testing.T) { checkNativeRecovery(t, scenario) })
	}
}

func checkNativeRecovery(t *testing.T, scenario string) {
	prior, ceiling := LaneStartAdmitted, config.EffortCeilingPath
	defer func() { LaneStartAdmitted, config.EffortCeilingPath = prior, ceiling }()
	LaneStartAdmitted = func() bool { return true }
	config.EffortCeilingPath = func() (string, error) { return "", nil }
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	ctx := context.Background()
	x := tick{res: &Result{}, ctx: ctx, now: now, deadline: now.Add(time.Minute), fb: &config.Fallbacks{}, reg: &health.Registry{Candidates: map[string]*health.Entry{}}}
	x.opts.Clock = func() time.Time { return now.Add(10 * time.Second) }
	x.loop.Name, x.loop.StateDir = "example", dir
	x.loop.Errors.FailoverOn = []string{"rate_limit"}
	x.loop.Errors.MaxReprompts = 3
	x.loop.SwitchBack.RetryEvery.Duration = time.Hour
	x.ctl.Enabled = true
	if err := control.Save(dir, x.ctl); err != nil {
		t.Fatal(err)
	}
	usage := strings.HasPrefix(scenario, "usage ")
	codex := strings.HasPrefix(scenario, "codex ")
	provider := "claude-code"
	lookups := 0
	if codex {
		clearLoginOverrides(t)
		provider = "codex"
		prior := runner.ReadCodexLimits
		defer func() { runner.ReadCodexLimits = prior }()
		runner.ReadCodexLimits = func(context.Context, string, []string) (runner.CodexLimits, error) {
			lookups++
			if lookups > 2 {
				return runner.CodexLimits{Blocked: true, Windows: []runner.CodexWindow{{Name: "primary", UsedPercent: 100}}}, nil
			}
			return runner.CodexLimits{}, nil
		}
	}
	if err := nativelane.Enable(dir, 3, 6, provider); err != nil {
		t.Fatal(err)
	}
	agent := func(model string) config.Agent {
		if codex {
			return config.Agent{Adapter: "codex", Group: model, Codex: &config.Codex{CLI: "/example/bin/codex", Model: model, RouteEffort: "medium", Sandbox: nativelane.CodexLaneSandbox, Env: map[string]string{"CODEX_HOME": filepath.Join(dir, "login")}}}
		}
		if usage && model == "first" {
			model = "claude-opus-4"
		}
		return config.Agent{Adapter: "claude", Group: model, Claude: &config.Claude{CLI: "/example/bin/claude", Model: model, Effort: "medium", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/example/login"}}}
	}
	x.loop.Agent = agent("first")
	for _, id := range []string{"second", "third"} {
		x.fb.Candidates = append(x.fb.Candidates, config.Candidate{ID: id, Lanes: config.LanesSame, Agent: agent(id)})
		x.reg.Record(id, probe.Result{OK: true, At: now})
	}
	x.cfg = &config.Config{Loop: x.loop, FallbackSet: x.fb}
	req := nativelane.Request{StateDir: dir, Loop: "example", ID: "docs", Route: state.Primary, Agent: x.loop.Agent, MoveRoutes: x.fb, Repo: t.TempDir(), Branch: "example-docs", Base: "main", PromptText: "Check the example."}
	deps := nativelane.Deps{Now: func() time.Time { return now.Add(-time.Hour) }, Git: func(context.Context, string, ...string) error { return nil }, Start: func(_ context.Context, _ config.Agent, path, _ string) error {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		for name, body := range map[string]string{
			"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "exit": "0", "session": "00000000-0000-4000-8000-000000000001",
			"stdout": `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day_first"}}
{"type":"result","subtype":"error_during_execution","api_error_status":429,"is_error":true,"session_id":"00000000-0000-4000-8000-000000000001"}`,
		} {
			if usage && name == "stdout" {
				body = strings.Split(body, "\n")[1]
				if scenario == "usage network" {
					body = strings.Replace(body, "429", "503", 1)
				}
				if scenario == "usage turn wins" {
					body = `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day"}}` + "\n" + body
				}
			}
			if codex && name == "stdout" {
				body = nativeCodexFailure
			}
			if err := os.WriteFile(filepath.Join(path, name), []byte(body), 0600); err != nil {
				return err
			}
		}
		return nil
	}}
	if _, err := nativelane.Spawn(ctx, req, deps); err != nil {
		t.Fatal(err)
	}
	if usage || codex || scenario == "fast failure" || scenario == "two ready" || scenario == "old lane" {
		req.ID, req.Branch = "more", "example-more"
		if scenario == "old lane" {
			req.MoveRoutes = nil
		}
		if _, err := nativelane.Spawn(ctx, req, deps); err != nil {
			t.Fatal(err)
		}
		if scenario == "old lane" {
			addNativeWindow(t, dir, req.ID)
		}
	}
	if scenario == "busy" {
		addNativeWindow(t, dir, "docs")
	}
	if usage {
		checkUsageRecovery(t, &x, scenario)
		return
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
	x.fb.Candidates[0].Disabled = !codex
	if scenario == "other login" {
		x.fb.Candidates[0].Claude.Env["CLAUDE_CONFIG_DIR"] = "/example/other"
		if err := state.SaveUsageLimit(dir, &state.UsageLimit{Target: "second", Provider: "claude-code", MoveLogin: nativelane.MoveLogin(x.fb.Candidates[0].Agent), Window: decide.LimitWindow{Key: "five_hour"}, ResetsAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if scenario == "home" {
		t.Setenv("HOME", t.TempDir())
	}
	if scenario == "endpoint" {
		t.Setenv("ANTHROPIC_BASE_URL", "https://api.example.com")
	}

	obs := x.observeNativeLanes(ctx, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, LimitWindow: decide.LimitWindow{Key: "seven_day_first"}})
	starts := 0
	obs = x.moveNativeLanes(obs, state.Primary, decide.Decision{Action: decide.Handoff}, true, func(_ context.Context, p nativelane.MovePlan, _ string, allowed func() bool) error {
		if scenario == "lower" || scenario == "unreadable" {
			path := filepath.Join(dir, "ceiling")
			body := `{"version":1,"effort":"low"}`
			if scenario == "unreadable" {
				body = "{"
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			config.EffortCeilingPath = func() (string, error) { return path, nil }
			if allowed() {
				t.Fatal("ignored changed ceiling")
			}
			return nativelane.ErrMoveHeld
		}
		if codex {
			if !allowed() {
				t.Fatal("blocked eligible step")
			}
			starts++
			if starts == 1 {
				if p.Lane.Route != "second" {
					t.Fatal("wrong first step")
				}
				if next, ok := x.nativeLaneStep(f.Lanes[1], state.Primary, obs, []string{"second"}); !ok || next.ID != "third" {
					t.Fatal("third step must be available")
				}
				if scenario == "codex fast" {
					path := nativelane.TurnDir(dir, p.Lane.ID)
					if err := os.WriteFile(filepath.Join(path, "run.json"), []byte(`{"startedAt":"2030-01-03T12:00:10Z"}`), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			return nil
		}
		if p.Lane.Route != "third" || !allowed() {
			t.Fatal("wrong or blocked step")
		}
		starts++
		if scenario == "fast failure" && starts == 1 {
			path := nativelane.TurnDir(dir, p.Lane.ID)
			if err := os.WriteFile(filepath.Join(path, "run.json"), []byte(`{"startedAt":"2030-01-03T12:00:10Z"}`), 0600); err != nil {
				t.Fatal(err)
			}
			addNativeWindow(t, dir, p.Lane.ID)
		}
		return nil
	})
	switch scenario {
	case "lower", "unreadable", "home", "endpoint", "old lane", "busy":
		if starts != 0 {
			t.Fatalf("started %d", starts)
		}
		if scenario == "busy" && !nativelane.RecordStatus(dir, "docs").Written {
			t.Fatal("no final record without a wake")
		}
		return
	case "codex fast", "codex ready":
		want := 1
		if scenario == "codex ready" {
			want = 2
		}
		if starts != want || lookups != 2 {
			t.Fatalf("starts %d want %d, lookups %d", starts, want, lookups)
		}
		if scenario == "codex fast" {
			f, _, err := nativelane.Load(dir)
			if err != nil || f.Lanes[1].Limit == nil || f.Lanes[1].Limit.Final {
				t.Fatal("second lane must wait for settlement", err)
			}
			x.now = now.Add(time.Minute)
			x.observeNativeLanes(ctx, decide.Observation{State: decide.Active})
			settled, _, err := nativelane.Load(dir)
			if err != nil || lookups != 3 || settled.Lanes[0].Limit == nil || !settled.Lanes[0].Limit.AllModels {
				t.Fatal("next check did not settle the login limit", err)
			}
		}
		return
	case "fast failure", "two ready":
		want := 1
		if scenario == "two ready" {
			want = 2
		}
		if starts != want {
			t.Fatalf("started %d want %d", starts, want)
		}
		return
	}
	if starts != 1 || obs.ActiveChildren != 1 || len(x.nativeLanes.Unannounced) != 0 {
		t.Fatalf("starts %d obs %+v lanes %+v", starts, obs, x.nativeLanes)
	}
	f, _, err = nativelane.Load(dir)
	if err != nil || f.Lanes[0].PendingMove != nil || len(f.Lanes[0].Moves) != 1 || f.Lanes[0].State != nativelane.Running {
		t.Fatalf("move %+v %v", f, err)
	}
	if nativelane.SpawnedSince(f, now.Add(5*time.Second)) != 1 || nativelane.SpawnedSince(f, now.Add(10*time.Second)) != 0 {
		t.Fatal("reservation clock did not match the rolling window")
	}
	msg, notices := x.nativeMovesText(decide.Decision{Action: decide.Wake, IdleWake: true, Reason: decide.IdleWakeReason}, prompt.Message{})
	if len(notices) != 1 || !strings.Contains(msg.Text, "access did not increase") {
		t.Fatalf("notice %q", msg.Text)
	}
}

func addNativeWindow(t *testing.T, dir, id string) {
	t.Helper()
	path := filepath.Join(nativelane.TurnDir(dir, id), "stdout")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	event := `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","resetsAt":1900000000}}`
	if err := os.WriteFile(path, append([]byte(event+"\n"), b...), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestNativeCodexLimitedTurnThroughResume(t *testing.T) {
	clearLoginOverrides(t)
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	orig := runner.ReadCodexLimits
	defer func() { runner.ReadCodexLimits = orig }()
	runner.ReadCodexLimits = func(context.Context, string, []string) (runner.CodexLimits, error) { return runner.CodexLimits{}, nil }
	const session = "00000000-0000-4000-8000-000000000001"
	dir := t.TempDir()
	cli := filepath.Join(dir, "cli")
	testexec.Script(t, cli, `#!/bin/sh
if [ "$2" = "resume" ]; then
 printf '%s\n' "$@" > args
 printf '%s\n' "$CODEX_HOME" "$LOOPTENDER_LANE_HANDOFF" "$LOOPTENDER_LANE_ID" > env
 cat > input
 echo '{"type":"thread.started","thread_id":"`+session+`"}'
 echo '{"type":"turn.completed"}'
else
 cat >/dev/null
 echo '{"type":"thread.started","thread_id":"`+session+`"}'
 echo '{"type":"turn.started"}'
 echo '{"type":"turn.failed","error":{"code":"usage_limit_reached"}}'
 exit 1
fi
`)
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := nativelane.Enable(dir, 1, 2, "codex"); err != nil {
		t.Fatal(err)
	}
	agent := func(model, effort string) config.Agent {
		return config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: cli, Model: model, RouteEffort: effort, Sandbox: nativelane.CodexLaneSandbox, Env: map[string]string{"CODEX_HOME": filepath.Join(dir, "login")}}}
	}
	from, to := agent("first", "medium"), agent("second", "high")
	fb := &config.Fallbacks{Candidates: []config.Candidate{{ID: "second", Lanes: config.LanesSame, Agent: to}}}
	req := nativelane.Request{StateDir: dir, Loop: "example", ID: "docs", Route: state.Primary, Agent: from, MoveRoutes: fb, Repo: t.TempDir(), Branch: "example-docs", Base: "main", PromptText: "Read the example."}
	ctx := context.Background()
	l, err := nativelane.Spawn(ctx, req, nativelane.Deps{Now: time.Now, Git: func(_ context.Context, _ string, args ...string) error { return os.MkdirAll(args[len(args)-2], 0700) }, Start: nativelane.StartHeadless})
	if err != nil {
		t.Fatal(err)
	}
	wait := func() {
		for until := time.Now().Add(10 * time.Second); time.Now().Before(until); {
			st, err := runner.Dir(nativelane.TurnDir(dir, l.ID)).Status()
			if err == nil && st.Phase == runner.Finished {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("turn did not finish")
	}
	wait()
	s, err := nativelane.Settle(ctx, dir, func(string) (config.Agent, bool) { return from, true }, time.Now(), true)
	if err != nil || len(s.Unannounced) != 1 || s.Unannounced[0].Limit == nil {
		t.Fatalf("limited %+v %v", s, err)
	}
	req.Route, req.Agent = "second", to
	t.Setenv("CODEX_API_KEY", "fictional")
	if _, err := nativelane.ReserveMove(s.Unannounced[0], from, req, config.LanesSame, time.Now(), 0); err == nil {
		t.Fatal("inherited a billing override")
	}
	t.Setenv("CODEX_API_KEY", "")
	if _, err := nativelane.MoveAtLimit(ctx, s.Unannounced[0], from, req, config.LanesSame, time.Now(), 0, func() bool { return true }, nativelane.ResumeHeadless); err != nil {
		t.Fatal(err)
	}
	wait()
	want := []string{"exec", "resume", "--json", "-m", "second", "-c", `sandbox_mode="workspace-write"`, "-c", "sandbox_workspace_write.writable_roots=[" + strconv.Quote(nativelane.OutDir(dir, l.ID)) + "]", "-c", `model_reasoning_effort="medium"`, session, "-"}
	for file, expected := range map[string]string{"args": strings.Join(want, "\n"), "env": filepath.Join(dir, "login") + "\n" + nativelane.HandoffPath(dir, l.ID) + "\n" + l.ID, "input": "Your last turn stopped at a usage limit. Check what is already done, continue the same task, and write the handoff at the end."} {
		b, err := os.ReadFile(filepath.Join(l.Worktree, file))
		if err != nil || strings.TrimSpace(string(b)) != expected {
			t.Errorf("%s %q %v", file, b, err)
		}
	}
}

func TestNativeLaneLimitDoesNotCrossLogins(t *testing.T) {
	now := time.Now()
	agent := func(folder string) config.Agent {
		return config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "first", Env: map[string]string{"CLAUDE_CONFIG_DIR": folder}}}
	}
	source := agent("/example/left")
	x := tick{now: now, fb: &config.Fallbacks{Candidates: []config.Candidate{{ID: "same", Agent: source}, {ID: "other", Agent: agent("/example/right")}}}}
	x.cfg = &config.Config{FallbackSet: x.fb}
	x.loop.Agent = source
	for _, target := range []string{"other", "removed"} {
		u := state.UsageLimit{Provider: "claude-code", Target: target, ResetsAt: now.Add(time.Hour), Window: decide.LimitWindow{Key: "five_hour"}}
		for _, a := range []config.Agent{source, agent("/example/right"), {Adapter: "codex", Codex: &config.Codex{}}} {
			x.loop.Agent = a
			_, ok := x.limitedLaneModels(nativelane.File{}, []state.UsageLimit{u})
			if ok != (a.Adapter == "codex") {
				t.Errorf("old limit on %s misapplied to %s", target, a.Adapter)
			}
		}
	}
	x.loop.Agent = source
	for _, id := range []string{"same", "other"} {
		_, ok := x.limitedLaneModels(nativelane.File{}, []state.UsageLimit{{Target: id, MoveLogin: nativelane.MoveLogin(map[string]config.Agent{"same": source, "other": agent("/example/right")}[id]), ResetsAt: now.Add(time.Hour), Window: decide.LimitWindow{Key: "five_hour"}}})
		if ok != (id == "other") {
			t.Errorf("scope for %s", id)
		}
	}
}

const nativeCodexFailure = `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-000000000001"}
{"type":"turn.failed","error":{"code":"usage_limit_reached"}}`

func TestNativeLaneWithoutPermissionStillReportsLoginLimit(t *testing.T) {
	for _, percent := range []int{100, 95, 0} {
		t.Run(strconv.Itoa(percent), func(t *testing.T) { checkCodexScope(t, percent, false) })
	}
	t.Run("retargeted", func(t *testing.T) { checkCodexScope(t, 100, true) })
}

func checkCodexScope(t *testing.T, percent int, retarget bool) {
	clearLoginOverrides(t)
	dir := t.TempDir()
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	orig := runner.ReadCodexLimits
	defer func() { runner.ReadCodexLimits = orig }()
	calls := 0
	runner.ReadCodexLimits = func(_ context.Context, _ string, env []string) (runner.CodexLimits, error) {
		calls++
		if retarget || !slices.Contains(env, "CODEX_HOME="+filepath.Join(dir, "example")) {
			t.Error("lookup for wrong login")
		}
		if slices.Contains(env, nativelane.EnvLaneID+"=sibling") {
			return runner.CodexLimits{}, nil
		}
		var windows []runner.CodexWindow
		if percent > 0 {
			windows = []runner.CodexWindow{{Name: "secondary", UsedPercent: percent}}
		}
		return runner.CodexLimits{Blocked: true, Windows: windows, ResetsAt: now.Add(time.Hour)}, nil
	}
	if err := nativelane.Enable(dir, 2, 3, "codex"); err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: "/example/bin/codex", Model: "first", RouteEffort: "medium", Sandbox: nativelane.CodexLaneSandbox, Env: map[string]string{"CODEX_HOME": filepath.Join(dir, "example")}}}
	req := nativelane.Request{StateDir: dir, Loop: "example", ID: "docs", Route: state.Primary, Agent: a, Repo: t.TempDir(), Branch: "example-docs", Base: "main", PromptText: "Check the example."}
	if retarget {
		req.MoveRoutes = &config.Fallbacks{Candidates: []config.Candidate{{ID: "next", Agent: a, Lanes: config.LanesSame}}}
	}
	deps := nativelane.Deps{Now: func() time.Time { return now.Add(-time.Hour) }, Git: func(context.Context, string, ...string) error { return nil }, Start: func(_ context.Context, _ config.Agent, path, _ string) error {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		for name, body := range map[string]string{
			"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "exit": "1", "session": "00000000-0000-4000-8000-000000000001",
			"stdout": `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-000000000001"}
{"type":"turn.failed","error":{"code":"usage_limit_reached"}}`,
		} {
			if err := os.WriteFile(filepath.Join(path, name), []byte(body), 0600); err != nil {
				return err
			}
		}
		return nil
	}}
	if _, err := nativelane.Spawn(ctx, req, deps); err != nil {
		t.Fatal(err)
	}
	x := tick{now: now, fb: &config.Fallbacks{Candidates: []config.Candidate{{ID: "next", Agent: a, Lanes: config.LanesSame}}}}
	x.loop.StateDir, x.loop.Agent = dir, a
	x.loop.SwitchBack.RetryEvery.Duration = time.Hour
	if !retarget {
		req.ID, req.Branch, req.MoveRoutes = "sibling", "example-sibling", x.fb
		if _, err := nativelane.Spawn(ctx, req, deps); err != nil {
			t.Fatal(err)
		}
	}
	if retarget {
		c := *a.Codex
		c.Env = map[string]string{"CODEX_HOME": filepath.Join(dir, "other")}
		x.loop.Agent.Codex = &c
	}
	x.cfg = &config.Config{Loop: x.loop, FallbackSet: x.fb}
	x.observeNativeLanes(ctx, decide.Observation{State: decide.Active})
	f, _, err := nativelane.Load(dir)
	if err != nil || len(f.Lanes) == 0 {
		t.Fatal(err)
	}
	l := f.Lanes[0]
	if l.MoveLogin != nativelane.MoveLogin(a) || l.Limit == nil {
		t.Fatal("lost original identity or limit")
	}
	if retarget {
		if calls != 0 || l.MoveSettings == "" {
			t.Fatal("unexpected lookup or lost enrollment")
		}
		if _, ok := x.limitedLaneModels(f, nil); !ok {
			t.Error("new login held")
		}
		x.loop.Agent = a
		if _, ok := x.limitedLaneModels(f, nil); ok {
			t.Error("old login not held with unknown scope")
		}
		return
	}
	if calls != 2 || len(f.Lanes) != 2 || !f.CanMove(f.Lanes[1], now, 0) || !l.Limit.AllModels || l.MoveSettings != "" || f.CanMove(l, now, 0) {
		t.Fatalf("scope or authority changed %+v", l)
	}
	if _, ok := x.limitedLaneModels(f, nil); ok {
		t.Fatal("ignored login-wide limit")
	}
}

func TestNativeLanePendingStepMustStillFollowTheSource(t *testing.T) {
	now := time.Now()
	x := tick{now: now, fb: &config.Fallbacks{}, reg: &health.Registry{Candidates: map[string]*health.Entry{}}}
	x.cfg = &config.Config{FallbackSet: x.fb}
	x.ctl.Enabled = true
	x.loop.Errors.FailoverOn = []string{"rate_limit"}
	x.loop.Errors.MaxReprompts = 3
	x.loop.SwitchBack.RetryEvery.Duration = time.Hour
	for _, id := range []string{"first", "second"} {
		x.fb.Candidates = append(x.fb.Candidates, config.Candidate{ID: id, Lanes: config.LanesSame, Agent: config.Agent{Adapter: "claude", Group: id, Claude: &config.Claude{Model: id}}})
		x.reg.Record(id, probe.Result{OK: true, At: now})
	}
	lane := nativelane.Lane{Route: "first", PendingMove: &nativelane.PendingMove{To: "second"}}
	check := func(want bool) {
		t.Helper()
		c, ok := x.nativeLaneStep(lane, "first", decide.Observation{State: decide.Idle}, nil)
		if ok != want || ok && c.ID != "second" {
			t.Fatalf("step %q ok %v want %v", c.ID, ok, want)
		}
	}
	check(true)
	steps := x.fb.Candidates
	steps[1].Group = "first"
	check(false)
	steps[1].Group = "second"
	steps[0], steps[1] = steps[1], steps[0]
	check(false)
	x.fb.Candidates = steps[:1]
	check(false)
}

func TestNativeLaneCoordinatorKeepsEveryWindow(t *testing.T) {
	const opus = `"seven_day_opus":{"status":"rejected"}`
	const sonnet = `"seven_day_sonnet":{"status":"rejected"}`
	const all = `"five_hour":{"status":"rejected"}`
	for _, windows := range []string{opus + "," + sonnet, sonnet + "," + opus, all + "," + opus + "," + sonnet, sonnet + "," + opus + "," + all} {
		dir := t.TempDir()
		id := "00000000-0000-4000-8000-000000000001"
		body := `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1900000000,"unifiedWindows":{` + windows + `}}}
{"type":"result","subtype":"error_during_execution","api_error_status":429,"is_error":true,"session_id":"` + id + `"}`
		for name, b := range map[string]string{"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "stdout": body, "exit": "1", "session": id} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0600); err != nil {
				t.Fatal(err)
			}
		}
		agent := func(model string) config.Agent {
			return config.Agent{Adapter: "claude", Provider: "claude-code", Group: model, Claude: &config.Claude{CLI: "/example/bin/claude", Model: model}}
		}
		x := tick{now: time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC), fb: &config.Fallbacks{}, reg: &health.Registry{Candidates: map[string]*health.Entry{}}, res: &Result{}}
		x.loop.Agent = agent("first")
		x.loop.StateDir = dir
		x.loop.Errors.FailoverOn = []string{"rate_limit"}
		x.loop.Errors.MaxReprompts = 3
		x.loop.SwitchBack.RetryEvery.Duration = time.Hour
		x.ctl.Enabled = true
		for _, model := range []string{"opus-small", "sonnet-small", "other"} {
			x.fb.Candidates = append(x.fb.Candidates, config.Candidate{ID: model, Agent: agent(model), Lanes: config.LanesSame})
			x.reg.Record(model, probe.Result{OK: true, At: x.now})
		}
		x.cfg = &config.Config{Loop: x.loop, FallbackSet: x.fb}
		obs, err := runner.NewClaude(*x.loop.Agent.Claude, dir).ObserveForLaneMoves(t.Context())
		if err != nil || !obs.ResetsAt.After(x.now) {
			t.Fatal("missing limit", err)
		}
		lane := nativelane.Lane{Route: state.Primary}
		check := func(obs decide.Observation, limited []string, available bool) {
			t.Helper()
			step, ok := x.nativeLaneStep(lane, state.Primary, obs, limited)
			if strings.Contains(windows, all) {
				if ok && available {
					t.Error("whole login ignored")
				}
			} else if !ok || !available || step.ID != "other" {
				t.Errorf("selected %q instead of other", step.ID)
			}
		}
		check(obs, nil, true)
		x.noteUsageLimit(state.Primary, x.loop.Agent, obs)
		u, err := state.LoadUsageLimit(dir)
		if err != nil || u == nil {
			t.Fatal("missing saved limit", err)
		}
		limited, ok := x.limitedLaneModels(nativelane.File{}, []state.UsageLimit{*u})
		check(decide.Observation{State: decide.Idle}, limited, ok)
	}
}

func TestNativeLaneLimitStaysWithLoginBeforeOptIn(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	if err := nativelane.Enable(dir, 2, 4, "claude-code"); err != nil {
		t.Fatal(err)
	}
	agent := func(folder string) config.Agent {
		return config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "first", Env: map[string]string{"CLAUDE_CONFIG_DIR": folder}}}
	}
	left, right := agent("/example/left"), agent("/example/right")
	req := nativelane.Request{StateDir: dir, Loop: "example", ID: "docs", Route: state.Primary, Agent: left, Repo: t.TempDir(), Branch: "example-docs", Base: "main", PromptText: "Check the example."}
	l, err := nativelane.Spawn(t.Context(), req, nativelane.Deps{Now: func() time.Time { return now.Add(-time.Hour) }, Git: func(context.Context, string, ...string) error { return nil }, Start: func(_ context.Context, _ config.Agent, path, _ string) error {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		id := "00000000-0000-4000-8000-000000000001"
		for name, b := range map[string]string{"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "stdout": `{"type":"result","subtype":"error_during_execution","api_error_status":429,"is_error":true,"session_id":"` + id + `"}`, "exit": "1", "session": id} {
			if err := os.WriteFile(filepath.Join(path, name), []byte(b), 0600); err != nil {
				return err
			}
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if l.MoveSettings != "" || l.MoveLogin != "" {
		t.Error("unexpected move fields before opt-in")
	}
	addNativeWindow(t, dir, l.ID)
	x := tick{now: now, fb: &config.Fallbacks{Candidates: []config.Candidate{{ID: "other", Lanes: config.LanesSame, Agent: left}}}}
	x.loop.StateDir, x.loop.Agent = dir, right
	x.cfg = &config.Config{Loop: x.loop, FallbackSet: x.fb}
	x.observeNativeLanes(t.Context(), decide.Observation{State: decide.Active})
	f, _, err := nativelane.Load(dir)
	if err != nil || len(f.Lanes) != 1 {
		t.Fatal(err)
	}
	if f.Lanes[0].MoveLogin != nativelane.MoveLogin(left) || f.Lanes[0].MoveSettings != "" || f.CanMove(f.Lanes[0], now, 0) {
		t.Fatal("expected only the original login when collecting the limit")
	}
	if _, ok := x.limitedLaneModels(f, nil); !ok {
		t.Error("new login held")
	}
	x.loop.Agent = left
	if _, ok := x.limitedLaneModels(f, nil); ok {
		t.Error("original login not held")
	}
}
