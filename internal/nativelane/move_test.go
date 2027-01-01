package nativelane

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func moveFixture(t *testing.T) (File, Lane, config.Agent, Request, time.Time) {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := Enable(dir, 1, 2, "claude-code"); err != nil {
		t.Fatal(err)
	}
	r := spawnRequest(t, dir, "docs")
	r.MoveRoutes = &config.Fallbacks{Candidates: []config.Candidate{{ID: "next", Lanes: config.LanesSame, Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "second"}}}}}
	r.Agent.Claude.Model = "first"
	r.Agent.Claude.Effort = "medium"
	r.Agent.Claude.PermissionMode = "acceptEdits"
	r.Agent.Claude.Env["CLAUDE_CONFIG_DIR"] = "/example/login"
	d := (&fakeSpawn{}).deps(now.Add(-time.Hour))
	l, err := Spawn(context.Background(), r, d)
	if err != nil {
		t.Fatal(err)
	}
	turn := TurnDir(dir, l.ID)
	if err := os.MkdirAll(turn, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "exit": "0",
		"stdout":  `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day_first","resetsAt":1900000000}}` + "\n" + `{"type":"result","subtype":"error_during_execution","api_error_status":429,"is_error":true,"session_id":"00000000-0000-4000-8000-000000000001"}`,
		"session": "00000000-0000-4000-8000-000000000001",
	} {
		if err := os.WriteFile(filepath.Join(turn, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ended, reset := now.Add(-time.Minute), now.Add(time.Hour)
	l.State, l.ErrorClass, l.SettledAt = Errored, string(decide.ErrRateLimit), &ended
	l.SessionID = "00000000-0000-4000-8000-000000000001"
	l.Limit = &Limit{Turn: l.SpawnedAt.Add(time.Minute), ResetsAt: &reset}
	f, _, err := Load(dir)
	if err != nil || f.Version != VersionWithMoves || f.Lanes[0].MoveSettings == "" {
		t.Fatalf("spawn record %v %v", f, err)
	}
	f.Lanes[0] = l
	if err := save(dir, f); err != nil {
		t.Fatal(err)
	}
	from := r.Agent
	next := *from.Claude
	next.Model, next.Effort = "second", "high"
	r.Agent.Claude = &next
	r.Route = "second"
	return f, l, from, r, now
}

func TestMoveReservationSurvivesBothCrashPoints(t *testing.T) {
	for _, archived := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "interrupted after archive"}[archived], func(t *testing.T) {
			_, l, from, r, now := moveFixture(t)
			p := HandoffPath(r.StateDir, l.ID)
			if err := os.WriteFile(p, []byte("earlier result"), 0600); err != nil {
				t.Fatal(err)
			}
			if archived {
				interruptAfterArchive(t, l, from, r, now)
				restoreMoveFolder(t, r.StateDir)
				f, _, err := Load(r.StateDir)
				if err != nil || f.Lanes[0].State != Errored || f.Lanes[0].PendingMove == nil || len(f.Lanes[0].Moves) != 0 {
					t.Fatalf("before save: %+v %v", f, err)
				}
				l = f.Lanes[0]
			}
			plan, err := ReserveMove(l, from, r, config.LanesSame, now, 0)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Agent.Effort() != "medium" || r.Agent.Effort() != "high" || plan.Agent.Claude.Workdir != l.Worktree || plan.Agent.Claude.Env[EnvHandoff] != p {
				t.Fatalf("agent %+v", plan.Agent.Claude)
			}
			restoreMoveFolder(t, r.StateDir)
			f, _, err := Load(r.StateDir)
			if err != nil || f.Version != 4 || ActiveOrUnknown(f) != 1 || SpawnedSince(f, now.Add(-24*time.Hour)) != 2 || SpawnedSince(f, l.SpawnedAt) != 1 || !LastChange(f).Equal(now) {
				t.Fatalf("after save: %+v %v", f, err)
			}
			got := f.Lanes[0]
			if got.State != Unknown || got.Route != "second" || got.SessionID != l.SessionID || got.Branch != l.Branch || got.Worktree != l.Worktree || got.Limit != nil || got.ErrorClass != "" || got.SettledAt != nil || len(got.Moves) != 1 || got.Moves[0].From != "primary" || !got.Moves[0].ResetsAt.Equal(*l.Limit.ResetsAt) {
				t.Fatalf("reservation %+v", got)
			}
			if err := os.WriteFile(filepath.Join(TurnDir(r.StateDir, l.ID), "run.json"), []byte(`{"startedAt":"2030-01-03T12:01:00Z"}`), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Settle(context.Background(), r.StateDir, func(string) (config.Agent, bool) { return r.Agent, true }, now.Add(2*time.Minute), true); err != nil {
				t.Fatal(err)
			}
			after, _, err := Load(r.StateDir)
			if err != nil || after.Lanes[0].State != Unknown || len(after.Lanes[0].Moves) != 1 {
				t.Fatal("later activity changed unknown outcome")
			}
			for _, expected := range []Lane{l, got} {
				if _, err := ReserveMove(expected, from, r, config.LanesSame, now, 0); !errors.Is(err, ErrMoveHeld) {
					t.Fatalf("second reservation: %v", err)
				}
			}
			b, err := os.ReadFile(filepath.Join(filepath.Dir(p), "handoff.before-move-1.json"))
			if err != nil || string(b) != "earlier result" {
				t.Fatalf("archive %q %v", b, err)
			}
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Fatalf("old handoff still present: %v", err)
			}
			raw, err := os.ReadFile(filepath.Join(Dir(r.StateDir), fileName))
			if err != nil || strings.Contains(string(raw), "/example/login") {
				t.Fatal("login folder in record or unreadable record")
			}
		})
	}
}

func TestMoveHoldsWithoutAuthorityOrRoom(t *testing.T) {
	for name, change := range map[string]func(*File, *Lane, *config.Agent, *Request){
		"disabled":      func(f *File, _ *Lane, _ *config.Agent, _ *Request) { f.Enabled = false },
		"daily":         func(f *File, _ *Lane, _ *config.Agent, _ *Request) { f.MaxPerDay = 1 },
		"slot":          func(f *File, _ *Lane, _ *config.Agent, _ *Request) { f.Lanes = append(f.Lanes, Lane{State: Unknown}) },
		"running":       func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.State = Running },
		"unknown":       func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.State = Unknown },
		"refusal":       func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.ErrorClass = "refused" },
		"restriction":   func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.ErrorClass = "restricted" },
		"policy":        func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.ErrorClass = "policy" },
		"unknown error": func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.ErrorClass = "unknown" },
		"reset":         func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.Limit.ResetsAt = l.SettledAt },
		"whole login":   func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.Limit.AllModels = true },
		"no session":    func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.SessionID = "" },
		"legacy":        func(_ *File, l *Lane, _ *config.Agent, _ *Request) { l.MoveSettings = "" },
		"edited source": func(_ *File, _ *Lane, a *config.Agent, _ *Request) { a.Claude.PermissionMode = "auto" },
		"account":       func(_ *File, _ *Lane, _ *config.Agent, r *Request) { r.Agent.Account = "second" },
		"home": func(_ *File, _ *Lane, _ *config.Agent, r *Request) {
			r.Agent.Claude.Env = map[string]string{"CLAUDE_CONFIG_DIR": "/example/other"}
		},
		"metered": func(_ *File, _ *Lane, _ *config.Agent, r *Request) { r.Agent.Billing = "metered" },
		"provider": func(_ *File, _ *Lane, _ *config.Agent, r *Request) {
			r.Agent = config.Agent{Adapter: "codex", Codex: &config.Codex{}}
		},
		"permission": func(_ *File, _ *Lane, _ *config.Agent, r *Request) { r.Agent.Claude.PermissionMode = "auto" },
		"folder": func(_ *File, _ *Lane, _ *config.Agent, r *Request) {
			r.Agent.Claude.ExtraArgs = []string{"--add-dir", "/example/more"}
		},
		"ceiling": func(_ *File, _ *Lane, _ *config.Agent, r *Request) { r.Bounds.Ceiling = "low" },
	} {
		t.Run(name, func(t *testing.T) {
			f, l, a, r, now := moveFixture(t)
			change(&f, &l, &a, &r)
			if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0); ok {
				t.Fatal("planned a move")
			}
		})
	}
}

func TestMoveOnlyOnChosenStepAndWithinFive(t *testing.T) {
	f, l, a, r, now := moveFixture(t)
	for _, s := range []string{"", config.LanesStay, "other"} {
		if _, ok := f.PlanMove(l, a, r, s, now, 0); ok {
			t.Fatalf("moved with %q", s)
		}
	}
	if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 5); ok {
		t.Fatal("sixth move")
	}
	r.Agent.Claude.PermissionMode = "plan"
	r.Agent.Claude.Effort = "low"
	plan, ok := f.PlanMove(l, a, r, config.LanesSame, now, 4)
	if !ok || plan.Agent.Effort() != "low" || plan.Agent.Claude.PermissionMode != "plan" {
		t.Fatalf("fifth move %+v", plan)
	}
}

func TestCodexMoveRequiresAnOrdinaryLane(t *testing.T) {
	f, l, _, r, now := moveFixture(t)
	for _, key := range accounts.LoginSelectors("codex", accounts.EnvironmentNames(os.Environ())) {
		t.Setenv(key, "")
	}
	f.LaneProvider = "codex"
	l.Adapter, l.SessionHome = "codex", SessionHomeDefault
	a := config.Agent{Adapter: "codex", Codex: &config.Codex{Model: "first", Sandbox: CodexLaneSandbox, RouteEffort: "medium"}}
	old, err := LaneAgent(a, l.Worktree, HandoffPath(r.StateDir, l.ID), l.ID)
	if err != nil {
		t.Fatal(err)
	}
	l.MoveSettings = moveSettings(old)
	l.MoveLogin = MoveLogin(old)
	r.Agent = config.Agent{Adapter: "codex", Codex: &config.Codex{Model: "second", Sandbox: CodexLaneSandbox, RouteEffort: "high"}}
	plan, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0)
	if !ok || plan.Agent.Effort() != "medium" {
		t.Fatal("ordinary lane held or effort raised")
	}
	l.ProfileNonce = strings.Repeat("a", 32)
	if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0); ok {
		t.Fatal("profile moved")
	}
}

func TestMoveLimitComesFromFinishedTurn(t *testing.T) {
	f, l, from, r, now := moveFixture(t)
	l.State, l.ErrorClass, l.Limit, l.SettledAt, l.SessionID = Running, "", nil, nil, ""
	f.Lanes[0] = l
	if err := save(r.StateDir, f); err != nil {
		t.Fatal(err)
	}
	if _, err := Settle(context.Background(), r.StateDir, func(string) (config.Agent, bool) { return from, true }, now, true); err != nil {
		t.Fatal(err)
	}
	f, _, err := Load(r.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	l = f.Lanes[0]
	if !f.CanMove(l, now, 0) || l.Limit.ResetsAt == nil || l.Limit.ResetsAt.Unix() != 1900000000 {
		t.Fatalf("settled %+v", l)
	}
}

func TestMoveRefusesChangedSessionAndPreservesBothHandoffs(t *testing.T) {
	_, l, a, r, now := moveFixture(t)
	p := HandoffPath(r.StateDir, l.ID)
	archive := filepath.Join(filepath.Dir(p), "handoff.before-move-1.json")
	session := filepath.Join(TurnDir(r.StateDir, l.ID), "session")
	if err := os.WriteFile(session, []byte("00000000-0000-4000-8000-000000000002"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReserveMove(l, a, r, config.LanesSame, now, 0); !errors.Is(err, ErrMoveHeld) {
		t.Fatalf("session changed: %v", err)
	}
	for path, body := range map[string]string{session: l.SessionID, p: "later", archive: "earlier"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReserveMove(l, a, r, config.LanesSame, now, 0); err == nil {
		t.Fatal("replaced an archive")
	}
	for path, body := range map[string]string{p: "later", archive: "earlier"} {
		if b, err := os.ReadFile(path); err != nil || string(b) != body {
			t.Fatalf("%q %v", b, err)
		}
	}
}

func TestMoveHistoryMustBeContinuousAndNeverReturn(t *testing.T) {
	f, l, _, r, now := moveFixture(t)
	first := Move{ToModel: "two", Started: true, From: "primary", FromModel: "one", To: "second", Turn: l.SpawnedAt.Add(time.Minute), At: now.Add(-30 * time.Minute), Effort: "low"}
	back := Move{ToModel: "one", Started: true, From: "second", FromModel: "two", To: "primary", Turn: now.Add(-20 * time.Minute), At: now.Add(-10 * time.Minute), Effort: "low"}
	l.Limit.Turn = now.Add(-2 * time.Minute)
	for _, moves := range [][]Move{{first}, {first, back}} {
		l.Moves = moves
		f.Lanes[0] = l
		if err := save(r.StateDir, f); !errors.Is(err, ErrRecord) {
			t.Fatal("saved invalid record")
		}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(Dir(r.StateDir), fileName)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReserveMove(l, r.Agent, r, config.LanesSame, now, 0); !errors.Is(err, ErrRecord) {
			t.Fatalf("accepted damaged record %v", err)
		}
		if err := Disable(r.StateDir); !errors.Is(err, ErrRecord) {
			t.Fatalf("rewrote invalid history %v", err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != string(raw) {
			t.Fatal("damaged file changed")
		}
	}
}

func restoreMoveFolder(t *testing.T, dir string) {
	t.Helper()
	snapshot := filepath.Join(t.TempDir(), "state")
	if err := os.Rename(dir, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dir, os.DirFS(snapshot)); err != nil {
		t.Fatal(err)
	}
}

func interruptAfterArchive(t *testing.T, l Lane, from config.Agent, r Request, now time.Time) {
	t.Helper()
	stop := errors.New("interrupted")
	_, err := reserveMove(l, from, r, config.LanesSame, now, 0, func(dir string, l Lane) error {
		if err := archiveHandoff(dir, l); err != nil {
			return err
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("archive: %v", err)
	}
}

func TestInterruptedMoveChecksSameTurnStepControlAndLimit(t *testing.T) {
	for _, why := range []string{"step", "setting", "control", "limit", "turn", "effort"} {
		t.Run(why, func(t *testing.T) {
			_, l, a, r, now := moveFixture(t)
			interruptAfterArchive(t, l, a, r, now)
			restoreMoveFolder(t, r.StateDir)
			f, _, err := Load(r.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			l = f.Lanes[0]
			setting := config.LanesSame
			switch why {
			case "step":
				r.Route = "third"
			case "setting":
				setting = config.LanesStay
			case "control":
				err = control.Save(r.StateDir, control.File{Enabled: true, Stop: true})
			case "limit":
				err = state.SaveUsageLimit(r.StateDir, &state.UsageLimit{Target: r.Route, ResetsAt: now.Add(time.Hour)})
			case "turn":
				err = os.WriteFile(filepath.Join(TurnDir(r.StateDir, l.ID), "run.json"), []byte(`{"startedAt":"2030-01-03T11:02:00Z"}`), 0600)
			case "effort":
				r.Agent.Claude.Effort = "low"
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ReserveMove(l, a, r, setting, now, 0); !errors.Is(err, ErrMoveHeld) {
				t.Fatalf("move: %v", err)
			}
			f, _, err = Load(r.StateDir)
			if err != nil || SpawnedSince(f, now.Add(-24*time.Hour)) != 1 || f.Lanes[0].PendingMove == nil {
				t.Fatal("changed reservation")
			}
		})
	}
}

func TestMoveRequiresTheFailedTurnsOwnLimit(t *testing.T) {
	_, l, _, r, now := moveFixture(t)
	st, err := runner.Dir(TurnDir(r.StateDir, l.ID)).Status()
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"500", "null", "403"} {
		bad := st
		bad.Stdout = []byte(strings.Replace(string(st.Stdout), "429", status, 1))
		if turnLimit(bad, "claude", l.SessionID) != nil {
			t.Fatal("earlier window overrode failure")
		}
	}
	for _, windows := range []string{
		`"five_hour":{"status":"rejected"},"seven_day_opus":{"status":"rejected"}`,
		`"seven_day_opus":{"status":"rejected"},"five_hour":{"status":"rejected"}`,
	} {
		mixed := st
		mixed.Stdout = []byte(strings.Replace(string(st.Stdout), `"resetsAt":1900000000`, `"unifiedWindows":{`+windows+`}`, 1))
		if limit := turnLimit(mixed, "claude", l.SessionID); limit == nil || !limit.AllModels {
			t.Fatal("shared window lost")
		}
	}
	st.Stdout = []byte(`{"type":"thread.started","thread_id":"` + l.SessionID + `"}` + "\n" + `{"type":"turn.failed","error":{"code":"unknown"}}`)
	if turnLimit(st, "codex", l.SessionID) != nil {
		t.Fatal("unknown turn moved")
	}
	st.Stdout = []byte(strings.Replace(string(st.Stdout), `"code":"unknown"`, `"status":429`, 1))
	if turnLimit(st, "codex", l.SessionID) == nil {
		t.Fatal("direct Codex limit lost")
	}
	l.Moves = []Move{{Turn: l.Limit.Turn, At: now}}
	if l.freshTurn(l.Limit.Turn) || !l.freshTurn(now.Add(time.Second)) {
		t.Fatal("failed turn reused or new turn refused")
	}
}

func TestMoveRecoversLinkedHandoffAndCanChooseAgain(t *testing.T) {
	_, l, a, r, now := moveFixture(t)
	p := HandoffPath(r.StateDir, l.ID)
	archive := filepath.Join(filepath.Dir(p), "handoff.before-move-1.json")
	if err := os.WriteFile(p, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("interrupted")
	_, err := reserveMove(l, a, r, config.LanesSame, now, 0, func(string, Lane) error {
		if err := os.Link(p, archive); err != nil {
			t.Fatal(err)
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot")
	if err := os.Rename(r.StateDir, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(snapshot, r.StateDir); err != nil {
		t.Fatal(err)
	}
	f, _, err := Load(r.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	l = f.Lanes[0]
	if err := ClearPendingMove(r.StateDir, l); err != nil {
		t.Fatal(err)
	}
	l.PendingMove = nil
	r.Route, r.Agent.Claude.Model = "third", "third"
	plan, err := ReserveMove(l, a, r, config.LanesSame, now, 0)
	if err != nil || plan.Lane.Route != "third" || len(plan.Lane.Moves) != 1 {
		t.Fatalf("new step %+v %v", plan.Lane, err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("earlier name kept")
	}
	if b, err := os.ReadFile(archive); err != nil || string(b) != "keep" {
		t.Fatal("archive lost")
	}
}

func TestMoveFamiliesAndUnlistedWindow(t *testing.T) {
	f, l, a, r, now := moveFixture(t)
	l.Limit.block("seven_day_unlisted")
	if len(l.Limit.Families) != 0 {
		t.Fatal("invented a family")
	}
	if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0); !ok {
		t.Fatal("unlisted window blocked another model")
	}
	r.Agent.Claude.Model = a.Model()
	if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0); ok {
		t.Fatal("unlisted window allowed failed model")
	}
	l.Limit.Model = "example-fable"
	l.Limit.block("seven_day_fable")
	l.Limit.block("seven_day_opus")
	l.Limit.block("seven_day_fable")
	r.Agent.Claude.Model = "example-fable"
	if len(l.Limit.Families) != 2 || !l.validMoves() || !l.Limit.Covers("example-opus") || !l.Limit.Covers("example-fable") || l.Limit.Covers("example-sonnet") {
		t.Fatalf("%+v", l.Limit)
	}
	if _, ok := f.PlanMove(l, a, r, config.LanesSame, now, 0); ok {
		t.Fatal("blocked family chosen")
	}
	l.Limit.Families = []string{"unlisted"}
	f.Lanes[0] = l
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(r.StateDir), fileName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(r.StateDir); !errors.Is(err, ErrRecord) {
		t.Fatal("unknown family accepted")
	}
}

func TestOlderWindowDoesNotMoveNetworkOrUnknownFailure(t *testing.T) {
	for _, code := range []string{"connection_error", "unclassified"} {
		f, l, a, r, now := moveFixture(t)
		if err := state.SaveUsageLimit(r.StateDir, &state.UsageLimit{Target: l.Route, ObservedAt: l.SpawnedAt, ResetsAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		l.State, l.ErrorClass, l.Limit, l.SettledAt = Running, "", nil, nil
		f.Lanes[0] = l
		if err := save(r.StateDir, f); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(TurnDir(r.StateDir, l.ID), "stdout")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(b), `"api_error_status":429`, `"api_error":"`+code+`"`, 1)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Settle(context.Background(), r.StateDir, func(string) (config.Agent, bool) { return a, true }, now, true); err != nil {
			t.Fatal(err)
		}
		f, _, err = Load(r.StateDir)
		if err != nil || f.Lanes[0].State != Errored || f.Lanes[0].Limit != nil || f.CanMove(f.Lanes[0], now, 0) {
			t.Fatalf("%s: %+v %v", code, f, err)
		}
	}
}

func TestSecondMoveRequiresNewFailedTurn(t *testing.T) {
	_, l, a, r, now := moveFixture(t)
	if _, err := ReserveMove(l, a, r, config.LanesSame, now, 0); err != nil {
		t.Fatal(err)
	}
	f, _, err := Load(r.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	f.MaxPerDay = 4
	f.Lanes[0].State = Running
	f.Lanes[0].Moves[0].Started = true
	if err := save(r.StateDir, f); err != nil {
		t.Fatal(err)
	}
	for _, fresh := range []bool{false, true} {
		if fresh {
			if err := os.WriteFile(filepath.Join(TurnDir(r.StateDir, l.ID), "run.json"), []byte(`{"startedAt":"2030-01-03T12:01:00Z"}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Settle(context.Background(), r.StateDir, func(string) (config.Agent, bool) { return r.Agent, true }, now.Add(2*time.Minute), true); err != nil {
			t.Fatal(err)
		}
		got, _, err := Load(r.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		next := r
		model := *r.Agent.Claude
		model.Model = "third"
		next.Route, next.Agent.Claude = "third", &model
		plan, ok := got.PlanMove(got.Lanes[0], r.Agent, next, config.LanesSame, now.Add(3*time.Minute), 1)
		if ok != fresh || ok && (len(plan.Lane.Moves) != 2 || plan.Agent.Effort() != "medium") {
			t.Fatalf("fresh %t plan %+v", fresh, plan)
		}
		if !fresh {
			if err := save(r.StateDir, f); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestOnlyAnEnabledMoveStepChangesTheSpawnRecord(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		disabled      bool
		want          int
	}{
		{"default", "", false, VersionWithProvider},
		{"off", config.LanesStay, false, VersionWithProvider},
		{"disabled", config.LanesSame, true, VersionWithProvider},
		{"enabled", config.LanesSame, false, VersionWithMoves},
		{"evidence only", config.LanesSame, false, VersionWithMoves},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := Enable(dir, 1, 2, "claude-code"); err != nil {
				t.Fatal(err)
			}
			r := spawnRequest(t, dir, "docs")
			r.MoveRoutes = &config.Fallbacks{Candidates: []config.Candidate{{ID: "small", Lanes: tc.setting, Disabled: tc.disabled, Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "small"}}}}}
			if tc.name == "evidence only" {
				r.Agent.Claude.Env["ANTHROPIC_BASE_URL"] = "https://example.com"
			}
			d := (&fakeSpawn{}).deps(time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC))
			home := t.TempDir()
			d.Getenv = func(name string) string {
				if name == homeVariable() {
					return home
				}
				return ""
			}
			if _, err := Spawn(context.Background(), r, d); err != nil {
				t.Fatal(err)
			}
			f, _, err := Load(dir)
			if err != nil || f.Version != tc.want || (f.Lanes[0].MoveLogin != "") != (tc.want == VersionWithMoves) || (f.Lanes[0].MoveSettings != "") != (tc.name == "enabled") {
				t.Fatalf("record %+v %v", f, err)
			}
			l := f.Lanes[0]
			if login := l.loginForLimits(dir); login == "" || login != loginOf(r.Agent, d.Getenv) {
				t.Fatal("lost the login for comparing limits")
			}
			if tc.want == VersionWithProvider {
				other := l
				other.SpawnedAt = l.SpawnedAt.Add(time.Minute)
				if other.loginForLimits(dir) != "" {
					t.Fatal("used another spawn's login")
				}
				path := filepath.Join(LaneDir(dir, l.ID), spawnLoginName)
				if err := os.WriteFile(path, []byte("incomplete"), 0o600); err != nil {
					t.Fatal(err)
				}
				if l.loginForLimits(dir) != "" {
					t.Fatal("used an unreadable login")
				}
			}
		})
	}
}

func TestMoveStartsOnceAndChecksControlAtStart(t *testing.T) {
	for _, result := range []string{"started", "unknown", "paused", "changed"} {
		t.Run(result, func(t *testing.T) {
			_, l, from, r, now := moveFixture(t)
			calls, starts := 0, 0
			enabled := true
			resume := func(_ context.Context, p MovePlan, dir string, guard func() bool) error {
				calls++
				f, _, err := Load(dir)
				if err != nil || f.Lanes[0].State != Unknown || len(f.Lanes[0].Moves) != 1 || f.Lanes[0].Moves[0].Started || p.Agent.Effort() != "medium" || p.Lane.SessionID != l.SessionID {
					t.Fatalf("before start %+v %v", f, err)
				}
				if result == "paused" {
					if err := control.Save(dir, control.File{Enabled: true, Paused: true}); err != nil {
						t.Fatal(err)
					}
				}
				enabled = result != "changed"
				if !guard() {
					return ErrMoveHeld
				}
				starts++
				if result == "unknown" {
					return errors.New("outcome unknown")
				}
				return nil
			}
			attempt := func() (bool, error) {
				return MoveAtLimit(context.Background(), l, from, r, config.LanesSame, now, 0, func() bool { return enabled }, resume)
			}
			charged, err := attempt()
			if !charged || (err == nil) != (result == "started") {
				t.Fatalf("charged %t err %v", charged, err)
			}
			restoreMoveFolder(t, r.StateDir)
			enabled = true
			if err := control.Save(r.StateDir, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if charged, err := attempt(); charged || err == nil || calls != 1 {
				t.Fatalf("retry: %t %v calls %d", charged, err, calls)
			}
			f, _, err := Load(r.StateDir)
			if err != nil || SpawnedSince(f, now.Add(-24*time.Hour)) != 2 {
				t.Fatalf("charges %+v %v", f, err)
			}
			got := f.Lanes[0]
			if (starts == 1) != (result == "started" || result == "unknown") || got.Moves[0].Started != (result == "started") || (got.State == Unknown) != (result != "started") {
				t.Fatalf("starts %d lane %+v", starts, got)
			}
			if result == "started" {
				if err := MovesTold(r.StateDir, []MoveNotice{{ID: l.ID, Move: got.Moves[0]}}); err != nil {
					t.Fatal(err)
				}
				f, _, err = Load(r.StateDir)
				if err != nil || !f.Lanes[0].Moves[0].Told {
					t.Fatalf("notice %+v %v", f, err)
				}
			}
		})
	}
}

func TestMoveRechecksTurnScopeAtStart(t *testing.T) {
	data, err := os.ReadFile("../adapter/runner/testdata/claude-weekly-limit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	weekly := strings.TrimSpace(string(data))
	for _, key := range []string{"seven_day", "five_hour", "seven_day_sonnet", "seven_day_other", "result"} {
		_, l, from, r, now := moveFixture(t)
		r.Agent.Claude.Model = "sonnet-small"
		plan, err := ReserveMove(l, from, r, config.LanesSame, now, 0)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(TurnDir(r.StateDir, l.ID), "stdout")
		body := strings.ReplaceAll(weekly, `"seven_day"`, `"`+key+`"`)
		if key == "result" {
			body = strings.Split(weekly, "\n")[2]
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		plan.Agent.Claude.CLI = filepath.Join(t.TempDir(), "example")
		called := false
		err = ResumeHeadless(t.Context(), plan, r.StateDir, func() bool { called = true; return false })
		if err == nil || called != (key == "seven_day_other") {
			t.Errorf("%s reached start guard %t, %v", key, called, err)
		}
	}
}

func TestMoveRechecksResetAtStart(t *testing.T) {
	_, l, a, r, now := moveFixture(t)
	at := now
	r.MoveClock = func() time.Time { return at }
	_, err := MoveAtLimit(t.Context(), l, a, r, config.LanesSame, now, 0, func() bool { return true }, func(_ context.Context, _ MovePlan, _ string, guard func() bool) error {
		at = *l.Limit.ResetsAt
		if guard() {
			t.Error("expired limit still permits a start")
		}
		return ErrMoveHeld
	})
	if !errors.Is(err, ErrMoveHeld) {
		t.Fatal(err)
	}
}
