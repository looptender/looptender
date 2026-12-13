package supervise

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func privateGrants(t *testing.T) {
	t.Helper()
	old := control.MoveGrantDir
	dir := filepath.Join(t.TempDir(), "move-grants")
	control.MoveGrantDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { control.MoveGrantDir = old })
}

func issueMove(t *testing.T, w *world, route, from string, at time.Time) {
	t.Helper()
	privateGrants(t)
	if err := control.IssueMove(w.dir, control.MoveRequest{ID: "move-example", Route: route, From: from, RequestedAt: at}, decide.PersonMoveTTL); err != nil {
		t.Fatal(err)
	}
}

func askMove(t *testing.T, w *world, route string, at time.Time) {
	t.Helper()
	issueMove(t, w, route, state.Primary, at)
}

func moveReports(w *world) []string {
	var out []string
	for _, e := range w.reports {
		if e.Type == personMoveReason {
			out = append(out, e.Data["outcome"].(string)+": "+e.Text)
		}
	}
	return out
}

func moveOutcomeIs(t *testing.T, w *world, outcome, code, route string, at time.Time) {
	t.Helper()
	o, err := control.LoadMoveOutcome(w.dir, at)
	if err != nil || o == nil || o.Outcome != outcome || o.Route != route || !o.At.Equal(at) || (code != "" && o.Reason != code) || o.Reason == "" {
		t.Fatalf("recorded outcome = %+v, %v; want %s/%s for %s at %v", o, err, outcome, code, route, at)
	}
	got := moveReports(w)
	if len(got) == 0 || !strings.HasPrefix(got[len(got)-1], o.Outcome+": ") {
		t.Fatalf("recorded outcome %+v does not match the last report %v", o, got)
	}
}

func moveRequestGone(t *testing.T, w *world) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(w.dir, control.MoveFileName)); !os.IsNotExist(err) {
		t.Fatalf("the move request is still waiting: %v", err)
	}
}

func TestPersonMoveToAnOptedInRouteStartsOneThread(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	askMove(t, w, "claude-other", t0.Add(-time.Minute))
	res := mustThreadTick(t, w, f, t0)
	if res.Action != "handoff" || res.Target != "claude-other" || res.Handoff == nil || res.Handoff.Reason != personMoveReason || res.Handoff.NewThread != "thr_created_1" {
		t.Fatalf("%+v handoff=%+v", res, res.Handoff)
	}
	if len(f.spawned) != 1 || len(p.sent) != 0 || p.stopped != 0 {
		t.Fatalf("spawns=%d; the conversation left behind was touched: sent=%d stopped=%d", len(f.spawned), len(p.sent), p.stopped)
	}
	st, _ := state.Load(w.dir)
	if st.NewThreadsCreated != 0 || !st.LastNewThreadAt.Equal(t0) || st.Target() != "claude-other" {
		t.Fatalf("a person's move counted against max_new_threads or skipped the spacing record: %+v", st)
	}
	if pt, err := control.LoadPersonThreads(w.dir); err != nil || pt.Created != 1 || !pt.LastAt.Equal(t0) {
		t.Fatalf("person threads = %+v, %v", pt, err)
	}
	moveRequestGone(t, w)
	if got := moveReports(w); len(got) != 1 || !strings.HasPrefix(got[0], "moved: ") || !strings.Contains(got[0], "claude-other") {
		t.Fatalf("reports %v", got)
	}
	moveOutcomeIs(t, w, "moved", "moved_new_thread", "claude-other", t0)
	for i := 1; i <= 3; i++ {
		mustThreadTick(t, w, f, t0.Add(time.Duration(i)*time.Minute))
	}
	if len(f.spawned) != 1 || len(moveReports(w)) != 1 {
		t.Fatalf("spawns=%d reports=%v", len(f.spawned), moveReports(w))
	}
}

func TestPersonMoveWithoutTheOptInCreatesNothing(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	askMove(t, w, "codex-main", t0)
	res := mustThreadTick(t, w, f, t0)
	c := w.adapters["codex-main"]
	if res.Action != "handoff" || res.Target != "codex-main" || len(f.spawned) != 0 || c == nil || len(c.sent) != 1 || c.activated != 1 || len(p.sent) != 0 {
		t.Fatalf("%+v spawns=%d codex=%+v", res, len(f.spawned), c)
	}
	if st, _ := state.Load(w.dir); st.NewThreadsCreated != 0 || st.TargetSetBy != state.SetByHandoff {
		t.Fatalf("state %+v", st)
	}
}

func TestPersonMoveThatCannotHappenIsDroppedNotHeld(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	delete(w.probeOK, "codex-main")
	askMove(t, w, "codex-main", t0)
	res := mustThreadTick(t, w, f, t0)
	if res.Action != "none" || res.Target != state.Primary || !strings.Contains(res.Reason, "did not happen") {
		t.Fatalf("%+v", res)
	}
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("a failed move held the loop")
	}
	moveRequestGone(t, w)
	if got := moveReports(w); len(got) != 1 || !strings.HasPrefix(got[0], "not_moved: ") {
		t.Fatalf("reports %v", got)
	}
	moveOutcomeIs(t, w, "not_moved", "not_moved", "codex-main", t0)
	probes := exactProbes(w, "codex-main")
	mustThreadTick(t, w, f, t0.Add(time.Minute))
	if exactProbes(w, "codex-main") != probes {
		t.Fatal("the move was retried")
	}
}

func TestPersonMoveRefusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*world, *fakeAdapter)
		route string
		age   time.Duration
		want  string
	}{
		{"pause wins", func(w *world, _ *fakeAdapter) {
			control.Update(w.dir, func(c *control.File) { c.Paused = true })
		}, "claude-other", 0, "paused"},
		{"stop wins", func(w *world, _ *fakeAdapter) {
			control.Update(w.dir, func(c *control.File) { c.Stop = true })
		}, "claude-other", 0, "stop was requested"},
		{"refused", func(_ *world, p *fakeAdapter) {
			p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRefused}
		}, "claude-other", 0, "never works around"},
		{"restricted", func(_ *world, p *fakeAdapter) {
			p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRestricted}
		}, "codex-main", 0, "never works around"},
		{"too soon", func(w *world, _ *fakeAdapter) {
			state.Save(w.dir, state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-30 * time.Minute)})
		}, "claude-other", 0, "less than an hour"},
		{"not configured", func(*world, *fakeAdapter) {}, "example-unknown", 0, "not an enabled route"},
		{"current route", func(*world, *fakeAdapter) {}, state.Primary, 0, "not an enabled route"},
		{"expired", func(*world, *fakeAdapter) {}, "claude-other", 31 * time.Minute, "more than 30 minutes ago"},
		{"auth hold of this check", func(_ *world, p *fakeAdapter) {
			p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}
		}, "codex-main", 0, "decided something other than waiting"},
		{"target gone", func(_ *world, p *fakeAdapter) {
			p.obs = decide.Observation{State: decide.Idle, Gone: true}
		}, "codex-main", 0, "decided something other than waiting"},
		{"unknown error after the re-prompts", func(w *world, p *fakeAdapter) {
			p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
			state.Save(w.dir, state.File{Reprompts: 99, LastRepromptAt: t0.Add(-time.Hour)})
		}, "codex-main", 0, "decided something other than waiting"},
		{"unknown error being re-prompted", func(_ *world, p *fakeAdapter) {
			p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
		}, "codex-main", 0, "decided something other than waiting"},
		{"skip handoff once", func(w *world, _ *fakeAdapter) {
			state.Save(w.dir, state.File{SkipHandoffOnce: true})
		}, "codex-main", 0, "may have been delivered"},
		{"observed-only route", func(w *world, p *fakeAdapter) {
			w.cfg.Loop.Adapter = config.SessionpipeAdapter
			p.obs = decide.Observation{State: decide.Idle}
		}, "codex-main", 0, "observed only; looptender does not send on it"},
		{"left the reviewed route", func(w *world, _ *fakeAdapter) {
			w.moveFrom = "claude-other"
		}, "codex-main", 0, "left the route the move was reviewed from"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, p, f := newThreadWorld(t)
			p.obs = decide.Observation{State: decide.Idle}
			c.setup(w, p)
			if w.moveFrom != "" {
				issueMove(t, w, c.route, w.moveFrom, t0.Add(-c.age))
			} else {
				askMove(t, w, c.route, t0.Add(-c.age))
			}
			res, _ := threadTick(t, w, f, t0, nil)
			if len(f.spawned) != 0 || res.Target != state.Primary || exactProbes(w, "claude-other") != 0 || exactProbes(w, "codex-main") != 0 {
				t.Fatalf("moved: %+v spawns=%d", res, len(f.spawned))
			}
			if a := w.adapters["codex-main"]; a != nil && len(a.sent) != 0 {
				t.Fatalf("codex-main was briefed: %v", a.sent)
			}
			moveRequestGone(t, w)
			if got := moveReports(w); len(got) != 1 || !strings.HasPrefix(got[0], "refused: ") || !strings.Contains(got[0], c.want) {
				t.Fatalf("reports %v", got)
			}
			code := ""
			for part, verdict := range map[string]string{"decided something other than waiting": "check_held", "left the route": "moved_away", "observed only": "observed_only", "may have been delivered": "skip_once", "more than 30 minutes": "expired"} {
				if strings.Contains(c.want, part) {
					code = verdict
				}
			}
			moveOutcomeIs(t, w, "refused", code, c.route, t0)
		})
	}
}

func TestPersonMoveAskedBeforeAPauseIsNotActedOnAfterResume(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	askMove(t, w, "codex-main", t0)
	control.Update(w.dir, func(c *control.File) { c.Paused = true })
	mustThreadTick(t, w, f, t0)
	control.Update(w.dir, func(c *control.File) { c.Paused = false })
	res := mustThreadTick(t, w, f, t0.Add(time.Minute))
	if res.Target != state.Primary || exactProbes(w, "codex-main") != 0 {
		t.Fatalf("moved after resume: %+v", res)
	}
}

func TestPersonMoveWithAnUnknownOutcomeHoldsAndIsNeverRetried(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	f.spawnErr, f.createdAnyway, f.unlisted = bb.ErrSpawnUncertain, true, true
	askMove(t, w, "claude-other", t0)
	res := mustThreadTick(t, w, f, t0)
	ctl, _ := control.Load(w.dir)
	if res.Action != "await_user" || !ctl.AwaitingUser || len(f.spawned) != 1 {
		t.Fatalf("%+v hold=%+v spawns=%d", res, ctl, len(f.spawned))
	}
	if got := moveReports(w); len(got) != 1 || !strings.HasPrefix(got[0], "held: ") {
		t.Fatalf("reports %v", got)
	}
	moveOutcomeIs(t, w, "held", "held", "claude-other", t0)
	control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
	askMove(t, w, "claude-other", t0.Add(2*time.Minute))
	mustThreadTick(t, w, f, t0.Add(2*time.Minute))
	if len(f.spawned) != 1 {
		t.Fatalf("a second creation was attempted: %d", len(f.spawned))
	}
}

func TestPersonMoveDroppedByAnEarlyExitIsReported(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	askMove(t, w, "codex-main", t0)
	if err := os.WriteFile(filepath.Join(w.dir, state.FileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := threadTick(t, w, f, t0, nil); err == nil {
		t.Fatal("a check with unreadable state succeeded")
	}
	moveRequestGone(t, w)
	if got := moveReports(w); len(got) != 1 || !strings.HasPrefix(got[0], "refused: ") || !strings.Contains(got[0], "stopped before it could decide") {
		t.Fatalf("reports %v", got)
	}
}

func TestMoveTargetsListOnlyWhatTheReviewAllows(t *testing.T) {
	w, _, _ := newThreadWorld(t)
	open := decide.Control{Enabled: true}
	ids := func(ts []MoveTarget) string {
		var out []string
		for _, m := range ts {
			out = append(out, m.ID+"="+m.Mode)
		}
		return strings.Join(out, ",")
	}
	all := ids(MoveTargets(w.cfg, state.File{}, open, t0))
	if !strings.Contains(all, "claude-other=new_thread") || !strings.Contains(all, "codex-main=") || strings.Contains(all, "primary") {
		t.Fatalf("targets = %s", all)
	}
	for name, gate := range map[string]decide.Control{
		"paused":    {Enabled: true, Paused: true},
		"stopped":   {Enabled: true, Stop: true},
		"held":      {Enabled: true, AwaitingUser: true},
		"completed": {Enabled: true, Completed: true},
		"disabled":  {},
	} {
		if got := MoveTargets(w.cfg, state.File{}, gate, t0); len(got) != 0 {
			t.Errorf("%s: %s", name, ids(got))
		}
	}
	capped := state.File{NewThreadsCreated: w.cfg.Loop.Limits.MaxNewThreads, LastNewThreadAt: t0.Add(-2 * time.Hour)}
	if got := ids(MoveTargets(w.cfg, capped, open, t0)); !strings.Contains(got, "claude-other=new_thread") || !strings.Contains(got, "codex-main") {
		t.Fatalf("at the automatic new-thread cap a person's move is still offered: %s", got)
	}
	soon := state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-time.Minute)}
	if got := ids(MoveTargets(w.cfg, soon, open, t0)); strings.Contains(got, "claude-other") {
		t.Fatalf("within the hour: %s", got)
	}
	if got := MoveTargets(w.cfg, state.File{DeclineHeldTarget: state.Primary}, open, t0); len(got) != 0 {
		t.Fatalf("declined: %s", ids(got))
	}
	if got := MoveTargets(w.cfg, state.File{NewThreadIntent: &state.NewThreadIntent{}}, open, t0); len(got) != 0 {
		t.Fatalf("an unknown creation on record: %s", ids(got))
	}
	if got := ids(MoveTargets(w.cfg, state.File{ActiveTarget: "codex-main"}, open, t0)); strings.Contains(got, "codex-main") {
		t.Fatalf("the current route is offered: %s", got)
	}
}

func TestPersonMoveIsNotCappedByMaxNewThreadsButIsSpaced(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	w.cfg.Loop.Limits.MaxNewThreads = 1
	state.Save(w.dir, state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-2 * time.Hour)})
	control.Update(w.dir, func(c *control.File) { c.Ownership = &control.Ownership{ThreadID: "thr_primary", Generation: 4} })
	askMove(t, w, "claude-other", t0)
	res := mustThreadTick(t, w, f, t0)
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser || ctl.Ownership == nil || ctl.Ownership.ThreadID != "thr_created_1" || ctl.Ownership.Generation != 5 {
		t.Fatalf("the new thread does not own the loop without a command, or a hold was added: %+v", ctl)
	}
	if res.Action != "handoff" || res.Target != "claude-other" || len(f.spawned) != 1 {
		t.Fatalf("a person's move at the automatic cap did not move: %+v spawns=%d", res, len(f.spawned))
	}
	if r := f.spawned[0]; r.Project != "proj_example" || r.Environment != "env_example" || len(f.places) != 1 || f.places[0] != "thr_primary" {
		t.Fatalf("the new thread was not placed in the source thread's environment: %+v places=%v", r, f.places)
	}
	if text := f.spawned[0].Prompt; !strings.Contains(text, "Continue from @thread:thr_primary.") {
		t.Fatalf("the first prompt does not continue the source thread: %q", text)
	}
	st, _ := state.Load(w.dir)
	if st.NewThreadsCreated != 1 || !st.LastNewThreadAt.Equal(t0) {
		t.Fatalf("automatic count or spacing changed wrongly: %+v", st)
	}
	moveOutcomeIs(t, w, "moved", "moved_new_thread", "claude-other", t0)

	w2, p2, f2 := newThreadWorld(t)
	p2.obs = decide.Observation{State: decide.Idle}
	state.Save(w2.dir, state.File{LastNewThreadAt: t0.Add(-30 * time.Minute)})
	askMove(t, w2, "claude-other", t0)
	mustThreadTick(t, w2, f2, t0)
	if len(f2.spawned) != 0 {
		t.Fatalf("a person's move inside the hour created a thread")
	}
	moveOutcomeIs(t, w2, "refused", "new_thread_spacing", "claude-other", t0)
}

func TestPersonMoveRefusedBeforeCreationIsUncountedOnlyInThePersonCount(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	state.Save(w.dir, state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-2 * time.Hour)})
	f.spawnErr = bb.ErrSpawnRefused
	askMove(t, w, "claude-other", t0)
	mustThreadTick(t, w, f, t0)
	st, _ := state.Load(w.dir)
	if st.NewThreadsCreated != 1 || st.NewThreadIntent != nil || !st.LastNewThreadAt.Equal(t0.Add(-2*time.Hour)) {
		t.Fatalf("a refused person creation changed the automatic record: %+v", st)
	}
	if pt, err := control.LoadPersonThreads(w.dir); err != nil || pt.Created != 0 {
		t.Fatalf("person threads after a refusal = %+v, %v", pt, err)
	}
}

func TestAMoveRequestStudioDidNotIssueNeverStartsAThread(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	privateGrants(t)
	w.cfg.Loop.Limits.MaxNewThreads = 1
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "codex-main" {
			c.Adapter, c.BB = "bb", &config.BB{NewThread: true, Model: "example-codex-model"}
		}
	}
	state.Save(w.dir, state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-2 * time.Hour)})
	routes := []string{"claude-other", "codex-main"}
	for i := 0; i < 6; i++ {
		at := t0.Add(time.Duration(i) * 61 * time.Minute)
		route := routes[i%2]
		if err := control.SaveMove(w.dir, control.MoveRequest{ID: "forged-" + route, Route: route, From: state.Primary, RequestedAt: at}); err != nil {
			t.Fatal(err)
		}
		res := mustThreadTick(t, w, f, at)
		if res.Target != state.Primary {
			t.Fatalf("check %d moved to %s", i, res.Target)
		}
		moveOutcomeIs(t, w, "refused", "not_issued", route, at)
		moveRequestGone(t, w)
	}
	if len(f.spawned) != 0 {
		t.Fatalf("a request Studio did not issue started %d threads", len(f.spawned))
	}
	if pt, err := control.LoadPersonThreads(w.dir); err != nil || pt.Created != 0 {
		t.Fatalf("person threads = %+v, %v", pt, err)
	}
	for _, r := range moveReports(w) {
		if !strings.Contains(r, "no person's Looptender Studio session issued") {
			t.Fatalf("report does not say the request was not issued: %q", r)
		}
	}
}

func TestPersonMovesKeepTheirOwnCapUntilAPersonRenews(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	w.cfg.Loop.Limits.MaxPersonThreads = 2
	state.Save(w.dir, state.File{LastNewThreadAt: t0.Add(-2 * time.Hour)})
	for i := 0; i < 2; i++ {
		if err := control.CountPersonThread(w.dir, 1, t0.Add(-3*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	askMove(t, w, "claude-other", t0)
	mustThreadTick(t, w, f, t0)
	if len(f.spawned) != 0 {
		t.Fatal("a person's move past its own cap started a thread")
	}
	moveOutcomeIs(t, w, "refused", "new_thread_cap", "claude-other", t0)
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("the person cap added a hold")
	}
	if _, err := control.RenewPersonThreads(w.dir, t0); err != nil {
		t.Fatal(err)
	}
	askMove(t, w, "claude-other", t0.Add(time.Minute))
	res := mustThreadTick(t, w, f, t0.Add(time.Minute))
	if res.Target != "claude-other" || len(f.spawned) != 1 {
		t.Fatalf("after a person renewed, the move did not start one thread: %+v spawns=%d", res, len(f.spawned))
	}
	if pt, err := control.LoadPersonThreads(w.dir); err != nil || pt.Created != 1 || pt.Renewals != 1 {
		t.Fatalf("person threads = %+v, %v", pt, err)
	}
}

func TestAnUnreadablePersonCountBlocksMovesThatStartAThread(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	if err := os.WriteFile(filepath.Join(w.dir, control.PersonThreadsFileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	askMove(t, w, "claude-other", t0)
	mustThreadTick(t, w, f, t0)
	if len(f.spawned) != 0 {
		t.Fatal("a corrupt person count let a move start a thread")
	}
	moveOutcomeIs(t, w, "refused", "person_count_unreadable", "claude-other", t0)
	if targets := MoveTargets(w.cfg, state.File{}, decide.Control{Enabled: true}, t0); strings.Contains(fmtTargets(targets), "claude-other") {
		t.Fatalf("a new-thread route is offered while the count cannot be read: %v", targets)
	}
}

func fmtTargets(ts []MoveTarget) string {
	var out []string
	for _, x := range ts {
		out = append(out, x.ID)
	}
	return strings.Join(out, ",")
}
