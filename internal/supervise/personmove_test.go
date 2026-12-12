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

func askMove(t *testing.T, w *world, route string, at time.Time) {
	t.Helper()
	if err := control.SaveMove(w.dir, control.MoveRequest{ID: "move-example", Route: route, From: state.Primary, RequestedAt: at}); err != nil {
		t.Fatal(err)
	}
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
	if st.NewThreadsCreated != 1 || !st.LastNewThreadAt.Equal(t0) || st.Target() != "claude-other" {
		t.Fatalf("state %+v", st)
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
		{"cap used", func(w *world, _ *fakeAdapter) {
			w.cfg.Loop.Limits.MaxNewThreads = 1
			state.Save(w.dir, state.File{NewThreadsCreated: 1})
		}, "claude-other", 0, "started its maximum"},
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
				if err := control.SaveMove(w.dir, control.MoveRequest{ID: "move-example", Route: c.route, From: w.moveFrom, RequestedAt: t0.Add(-c.age)}); err != nil {
					t.Fatal(err)
				}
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
	if got := ids(MoveTargets(w.cfg, capped, open, t0)); strings.Contains(got, "claude-other") || !strings.Contains(got, "codex-main") {
		t.Fatalf("at the new-thread cap: %s", got)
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
