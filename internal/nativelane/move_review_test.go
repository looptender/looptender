package nativelane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/state"
)

func TestMoveCannotInheritLoginOrBilling(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "CODEX_API_KEY", "OPENAI_BASE_URL"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			req := spawnRequest(t, dir, "docs")
			if strings.HasPrefix(name, "CODEX") || strings.HasPrefix(name, "OPENAI") {
				req.Agent = config.Agent{Adapter: "codex", Codex: &config.Codex{Sandbox: CodexLaneSandbox, Model: "first"}}
			} else {
				req.Agent.Claude.Model = "first"
			}
			if err := Enable(dir, 1, 2, RouteProvider(req.Agent)); err != nil {
				t.Fatal(err)
			}
			req.MoveRoutes = &config.Fallbacks{Candidates: []config.Candidate{{ID: "next", Lanes: config.LanesSame, Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "second"}}}}}
			t.Setenv(name, "fictional")
			got, err := Spawn(context.Background(), req, (&fakeSpawn{}).deps(time.Now()))
			if err != nil || got.MoveSettings != "" {
				t.Fatal("saved move settings with an inherited override", err)
			}
		})
	}
	for _, name := range []string{"HOME", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN"} {
		t.Run("resume "+name, func(t *testing.T) {
			_, l, a, r, now := moveFixture(t)
			t.Setenv(name, t.TempDir())
			if _, err := ReserveMove(l, a, r, config.LanesSame, now, 0); !errors.Is(err, ErrMoveHeld) {
				t.Fatal("changed supervisor environment accepted", err)
			}
		})
	}
}

func TestContradictoryMoveEvidence(t *testing.T) {
	f, l, a, r, now := moveFixture(t)
	p := filepath.Join(TurnDir(r.StateDir, l.ID), "stdout")
	result := `{"type":"result","subtype":"error_during_execution","api_error_status":429,"is_error":true,"session_id":"` + l.SessionID + `"}`
	for _, stream := range []string{
		strings.Replace(result, `"api_error_status":429`, `"stop_reason":"refusal"`, 1) + "\n" + result,
		strings.Replace(result, `"api_error_status":429,`, "", 1) + "\n" + `{"type":"other","api_error_status":429}`,
		result + "\n" + result,
		strings.Replace(result, `"api_error_status":429`, `"api_error_status":429,"api_error":"connection_error"`, 1),
		strings.Replace(result, `"is_error":true`, `"is_error":false`, 1),
	} {
		if err := os.WriteFile(p, []byte(stream), 0600); err != nil {
			t.Fatal(err)
		}
		if err := save(r.StateDir, f); err != nil {
			t.Fatal(err)
		}
		if _, err := ReserveMove(l, a, r, config.LanesSame, now, 0); !errors.Is(err, ErrMoveHeld) {
			t.Error("ambiguous reservation", err)
		}
		running := l
		running.State, running.ErrorClass, running.Limit, running.SettledAt = Running, "", nil, nil
		if got := readTurn(context.Background(), r.StateDir, running, func(string) (config.Agent, bool) { return a, true }); got.Limit != nil {
			t.Error("ambiguous settlement")
		}
	}
	st, err := runner.Dir(TurnDir(r.StateDir, l.ID)).Status()
	if err != nil {
		t.Fatal(err)
	}
	start := `{"type":"thread.started","thread_id":"` + l.SessionID + `"}`
	end := `{"type":"turn.failed","error":{"code":"usage_limit_reached"}}`
	for _, stream := range []string{strings.Replace(start, "000001", "000002", 1) + "\n" + end + "\n" + start, end + "\n" + start, start + "\n" + `{"type":"error","code":"rate_limit_exceeded"}` + "\n" + end, start + "\n" + end + "\n" + end} {
		st.Stdout = []byte(stream)
		if turnLimit(st, "codex", l.SessionID) != nil {
			t.Error("ambiguous Codex failure")
		}
	}
}

func TestMoveScopeFromUnlistedFamily(t *testing.T) {
	_, l, a, r, _ := moveFixture(t)
	a.Claude.Model = "example-iris-large"
	path := filepath.Join(TurnDir(r.StateDir, l.ID), "stdout")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"seven_day_iris", "five_hour", "seven_day_other"} {
		b := strings.Replace(string(raw), `"status":"rejected","rateLimitType":"seven_day_first"`, `"status":" rejected ","rateLimitType":" `+key+` "`, 1)
		if err := os.WriteFile(path, []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
		got := readTurn(context.Background(), r.StateDir, l, func(string) (config.Agent, bool) { return a, true })
		if got.Limit == nil || got.Limit.AllModels != (key == "five_hour") || got.Limit.Covers("example-iris-small") != (key != "seven_day_other") {
			t.Errorf("%s %+v", key, got.Limit)
		}
	}
}

func TestMoveRespectsExistingFinalRecord(t *testing.T) {
	f, l, a, r, now := moveFixture(t)
	recordFinished(context.Background(), r.StateDir, f, now)
	if !RecordStatus(r.StateDir, l.ID).Written {
		t.Fatal("missing final record")
	}
	if _, err := ReserveMove(l, a, r, config.LanesSame, now, 0); !errors.Is(err, ErrMoveHeld) {
		t.Fatal("moved after final record", err)
	}
}

func TestMoveArchivedResultRemainsWithFailedTurn(t *testing.T) {
	for _, cancel := range []bool{true, false} {
		_, l, a, r, now := moveFixture(t)
		p := HandoffPath(r.StateDir, l.ID)
		b := []byte(`{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["example/evidence.md"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}`)
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		interruptAfterArchive(t, l, a, r, now)
		restoreMoveFolder(t, r.StateDir)
		f, _, err := Load(r.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		l = f.Lanes[0]
		if cancel {
			if err := ClearPendingMove(r.StateDir, l); err != nil {
				t.Fatal(err)
			}
			if !readHandoff(r.StateDir, l.ID).Valid {
				t.Error("failed turn handoff missing")
			}
		} else {
			plan, err := ReserveMove(l, a, r, config.LanesSame, now, 0)
			if err != nil {
				t.Fatal(err)
			}
			if readHandoff(r.StateDir, l.ID).Valid {
				t.Fatal("old handoff applied to new turn")
			}
			l = plan.Lane
			l.State = Settled
			l.Moves[0].Started = true
			l.SettledAt = &now
			b = append(b, '\n')
			if err := os.WriteFile(p, b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		rec, err := BuildRecord(RecordInput{StateDir: r.StateDir, Lane: l, ObservedAt: now})
		sum := sha256.Sum256(b)
		if err != nil || !strings.Contains(string(rec.Publishable), hex.EncodeToString(sum[:])) {
			t.Error("wrong final handoff digest", err)
		}
	}
}

func TestMoveHistoryRejectsOnlyBrokenLinkOrTriedStep(t *testing.T) {
	f, l, a, r, now := moveFixture(t)
	first := Move{From: "old", To: "prior", FromModel: "old", ToModel: "prior", Started: true, Turn: l.SpawnedAt.Add(time.Minute), At: now.Add(-40 * time.Minute), Effort: "medium"}
	second := Move{From: "prior", To: "primary", FromModel: "prior", ToModel: a.Model(), Started: true, Turn: now.Add(-30 * time.Minute), At: now.Add(-20 * time.Minute), Effort: "medium"}
	l.Moves = []Move{first, second}
	l.Limit.Turn = now.Add(-time.Minute)
	if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0); !ok {
		t.Fatal("positive chain refused")
	}
	r.Route = "old"
	if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0); ok {
		t.Fatal("tried step allowed")
	}
	l.Moves[0].To = "different"
	if l.validMoves() {
		t.Fatal("broken adjacent link accepted")
	}
}

func TestMoveFamilyDoesNotChangeSharedWindow(t *testing.T) {
	if (decide.LimitWindow{Key: "seven_day_fable"}).Model() != "" {
		t.Fatal("changed shared window classification")
	}
}

func TestMoveReservationSamplesClockUnderLock(t *testing.T) {
	_, l, a, r, now := moveFixture(t)
	r.MoveClock = func() time.Time { return now.Add(10 * time.Second) }
	if _, err := ReserveMove(l, a, r, config.LanesSame, now, 0); err != nil {
		t.Fatal(err)
	}
	restoreMoveFolder(t, r.StateDir)
	f, _, err := Load(r.StateDir)
	if err != nil || SpawnedSince(f, now.Add(5*time.Second)) != 1 || SpawnedSince(f, now.Add(10*time.Second)) != 0 {
		t.Fatal("wrong reservation time", err)
	}
}

func TestMoveSettingsExcludeEnvironmentValues(t *testing.T) {
	a := config.Agent{Adapter: "claude", Claude: &config.Claude{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "fictional-first"}}}
	before := moveSettings(a)
	a.Claude.Env["ANTHROPIC_AUTH_TOKEN"] = "fictional-second"
	if before == "" || before != moveSettings(a) {
		t.Fatal("credential value used in digest")
	}
}

func TestMoveCannotInheritEndpointAcrossReload(t *testing.T) {
	for _, key := range accounts.LoginSelectors("codex", accounts.EnvironmentNames(os.Environ())) {
		t.Setenv(key, "")
	}
	dir := t.TempDir()
	if err := Enable(dir, 1, 2, "codex"); err != nil {
		t.Fatal(err)
	}
	reload := func(host string) Request {
		cfg, err := config.Parse([]byte(`version: 1
loop:
  name: example-loop
  state_dir: state
  adapter: codex
  prompt: Continue.
  codex:
    workdir: /example/project
    model: first
    sandbox: workspace-write
    env:
      OPENAI_BASE_URL: https://` + host + `.example.com
`))
		if err != nil {
			t.Fatal(err)
		}
		list := config.Routes{Version: 1, Routes: []config.Route{{ID: "second", Provider: "codex", Model: "second", Group: "second", Enter: config.EnterHeadless, Lanes: config.LanesSame}}}
		r := spawnRequest(t, dir, "docs")
		r.Agent = cfg.Loop.Agent
		r.MoveRoutes, _ = list.Resolve(cfg.Loop)
		if !r.MoveRoutes.MovesNativeLanes() || r.MoveRoutes.Candidates[0].Codex.Env["OPENAI_BASE_URL"] != r.Agent.Codex.Env["OPENAI_BASE_URL"] {
			t.Fatal("endpoint missing on resolved step")
		}
		return r
	}
	l, err := Spawn(t.Context(), reload("one"), (&fakeSpawn{}).deps(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	after := reload("two")
	if l.MoveSettings != "" || moveSettings(after.Agent) != "" || moveSettings(after.MoveRoutes.Candidates[0].Agent) != "" {
		t.Error("configured endpoint allowed a move")
	}
}

func TestMoveCodexCausesAtSettlementAndReservation(t *testing.T) {
	for _, key := range accounts.LoginSelectors("codex", accounts.EnvironmentNames(os.Environ())) {
		t.Setenv(key, "")
	}
	prior := runner.ReadCodexLimits
	defer func() { runner.ReadCodexLimits = prior }()
	runner.ReadCodexLimits = func(context.Context, string, []string) (runner.CodexLimits, error) { return runner.CodexLimits{}, nil }
	for _, cause := range []string{"usage_limit_reached", "connection_error", "authentication_error", "billing_error", "refusal", "unknown"} {
		f, l, _, r, now := moveFixture(t)
		f.LaneProvider = "codex"
		l.Adapter, l.SessionHome = "codex", SessionHomeDefault
		agent := func(model string) config.Agent {
			return config.Agent{Adapter: "codex", Codex: &config.Codex{Model: model, RouteEffort: "medium", Sandbox: CodexLaneSandbox}}
		}
		a := agent("first")
		old, err := LaneAgent(a, l.Worktree, HandoffPath(r.StateDir, l.ID), l.ID)
		if err != nil {
			t.Fatal(err)
		}
		l.MoveLogin, l.MoveSettings = MoveLogin(old), moveSettings(old)
		f.Lanes[0] = l
		if err := save(r.StateDir, f); err != nil {
			t.Fatal(err)
		}
		r.Agent = agent("second")
		body := `{"type":"thread.started","thread_id":"` + l.SessionID + `"}
{"type":"turn.failed","error":{"code":"usage_limit_reached","type":"` + cause + `"}}`
		if err := os.WriteFile(filepath.Join(TurnDir(r.StateDir, l.ID), "stdout"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		running := l
		running.State, running.SettledAt, running.Limit, running.ErrorClass = Running, nil, nil, ""
		got := readTurn(t.Context(), r.StateDir, running, func(string) (config.Agent, bool) { return a, true })
		_, err = ReserveMove(l, a, r, config.LanesSame, now, 0)
		want := cause == "usage_limit_reached"
		if (got.Limit != nil) != want || (err == nil) != want {
			t.Errorf("cause %s settlement %v reservation %v", cause, got.Limit, err)
		}
	}
}

func TestMoveEndpointsAndRouterSettings(t *testing.T) {
	for _, codex := range []bool{false, true} {
		a := config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "first"}}
		key, file := "ANTHROPIC_BASE_URL", "settings.json"
		if codex {
			a = config.Agent{Adapter: "codex", Codex: &config.Codex{Model: "first", Sandbox: CodexLaneSandbox}}
			key, file = "OPENAI_BASE_URL", pointer.CodexProfileFile
		}
		for _, k := range accounts.LoginSelectors(RouteProvider(a), accounts.EnvironmentNames(os.Environ())) {
			t.Setenv(k, "")
		}
		home := t.TempDir()
		env := map[string]string{SessionHomeEnv(a.Adapter): home}
		if codex {
			a.Codex.Env = env
		} else {
			a.Claude.Env = env
		}
		p := pointer.Pointer{BaseURL: "https://router.example.com", Secret: "fictional", Codex: codex}
		data, _, err := pointer.Point(nil, p)
		if err != nil || !strings.Contains(string(data), p.BaseURL) {
			t.Fatal("missing settings", err)
		}
		if err := os.WriteFile(filepath.Join(home, file), data, 0600); err != nil {
			t.Fatal(err)
		}
		if os.Getenv(key) != "" || moveSettings(a) == "" {
			t.Error("router settings treated as process environment")
		}
		for _, url := range []string{"https://one.example.com", "https://two.example.com"} {
			env[key] = url
			if moveSettings(a) != "" {
				t.Errorf("%s enrolled", key)
			}
		}
	}
}

func TestMoveIdentityAloneNeverGrantsPermission(t *testing.T) {
	f, l, a, r, now := moveFixture(t)
	l.MoveSettings = ""
	l.Limit = nil
	l.State, l.ErrorClass, l.SettledAt = Running, "", nil
	f.Lanes[0] = l
	if err := save(r.StateDir, f); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(r.StateDir)
	if err != nil || got.Version != VersionWithMoves || got.Lanes[0].MoveLogin != MoveLogin(a) {
		t.Fatal("lost original login", err)
	}
	l.State, l.ErrorClass, l.SettledAt = Errored, string(decide.ErrRateLimit), &now
	l.Limit = &Limit{Final: true, Turn: l.SpawnedAt.Add(time.Minute)}
	for _, login := range []string{l.MoveLogin, ""} {
		l.MoveLogin = login
		if !l.validMoves() || f.CanMove(l, now, 0) {
			t.Fatal("evidence needs no authority")
		}
	}
}

func TestMoveRecentLimitKeepsOriginalLoginUntilSettled(t *testing.T) {
	f, l, _, r, now := moveFixture(t)
	l.State, l.Limit, l.ErrorClass, l.SettledAt = Running, nil, "", nil
	for _, login := range []string{l.MoveLogin, ""} {
		l.MoveLogin = login
		f.Lanes[0] = l
		current := config.Agent{Adapter: "claude", Claude: &config.Claude{Env: map[string]string{"CLAUDE_CONFIG_DIR": "/example/other"}}}
		got := f.WithRecentLimits(t.TempDir(), func(string) (config.Agent, bool) { return current, true }, now)
		if got.Lanes[0].Limit != nil {
			t.Fatal("missing turn counted")
		}
		got = f.WithRecentLimits(r.StateDir, func(string) (config.Agent, bool) { return current, true }, now)
		if got.Lanes[0].Limit == nil || !got.Lanes[0].Limit.AllModels || got.Lanes[0].MoveLogin != login || f.Lanes[0].Limit != nil {
			t.Fatal("lost scope or assigned current login")
		}
	}
}

func weeklyClaudeTurn(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../adapter/runner/testdata/claude-weekly-limit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestMoveClaudeWeeklyScope(t *testing.T) {
	weekly := weeklyClaudeTurn(t)
	lines := strings.Split(weekly, "\n")
	for _, tc := range []struct {
		name, body string
		all        bool
	}{
		{"weekly", weekly, true},
		{"result only", lines[2], true},
		{"unnamed", strings.ReplaceAll(weekly, `"seven_day"`, `""`), true},
		{"family", strings.ReplaceAll(weekly, `"seven_day"`, `"seven_day_first"`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, l, a, r, now := moveFixture(t)
			path := filepath.Join(TurnDir(r.StateDir, l.ID), "stdout")
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := ReserveMove(l, a, r, config.LanesSame, now, 0)
			if (err == nil) == tc.all {
				t.Errorf("reservation with all=%t: %v", tc.all, err)
			}
			l.State, l.ErrorClass, l.Limit, l.SettledAt, l.SessionID = Running, "", nil, nil, ""
			f.Lanes[0] = l
			if err := save(r.StateDir, f); err != nil {
				t.Fatal(err)
			}
			if _, err := Settle(t.Context(), r.StateDir, func(string) (config.Agent, bool) { return a, true }, now, true); err != nil {
				t.Fatal(err)
			}
			got, _, err := Load(r.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			limit := got.Lanes[0].Limit
			if limit == nil || limit.AllModels != tc.all || got.CanMove(got.Lanes[0], now, 0) == tc.all {
				t.Fatalf("wrong scope %+v", limit)
			}
			if tc.name == "result only" {
				if limit.ResetsAt != nil {
					t.Error("invented reset")
				}
			} else if limit.ResetsAt == nil || limit.ResetsAt.Unix() != 1900000000 {
				t.Error("lost reset")
			}
		})
	}
}

func TestMoveClaudeEveryCauseMustAgree(t *testing.T) {
	_, l, _, r, _ := moveFixture(t)
	st, err := runner.Dir(TurnDir(r.StateDir, l.ID)).Status()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(weeklyClaudeTurn(t), "\n")
	for _, tc := range []struct {
		line     int
		from, to string
	}{
		{1, `"error":"rate_limit"`, `"error":"connection_error"`},
		{1, "usage_limit_reached", "authentication_error"},
		{1, "rate_limit_error", "billing_error"},
		{1, "429", "503"},
		{1, "stop_sequence", "refusal"},
		{2, "rate_limit_error", "connection_error"},
		{2, "usage_limit_reached", "refusal"},
		{2, "stop_sequence", "end_turn"},
		{2, `"terminal_reason":"api_error"`, `"terminal_reason":"completed"`},
		{2, "true", "false"},
	} {
		copyLines := append([]string(nil), lines...)
		copyLines[tc.line] = strings.Replace(copyLines[tc.line], tc.from, tc.to, 1)
		if copyLines[tc.line] == lines[tc.line] {
			t.Fatal("missing fixture field", tc)
		}
		st.Stdout = []byte(strings.Join(copyLines, "\n"))
		if turnLimit(st, "claude", l.SessionID, "first") != nil {
			t.Error("accepted conflicting cause", tc)
		}
	}
}

func TestMoveClaudeSavedLimitWithoutWindowHoldsLogin(t *testing.T) {
	limit, applies := UsageLimitFor(state.UsageLimit{Provider: "claude-code", MoveModel: "first"}, "claude-code", "")
	if !applies || !limit.AllModels {
		t.Fatal("missing window treated as a model limit")
	}
}
