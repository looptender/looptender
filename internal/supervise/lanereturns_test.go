package supervise

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func (l *bbLane) finish(at time.Time) {
	l.log(at, "turn/completed", `{"providerThreadId":"p1","status":"completed"}`)
	l.status = "idle"
}

func movedBBWorld(t *testing.T, ids ...string) *bbWorld {
	t.Helper()
	w := newBBWorld(t, ids...)
	w.tick(t, t0)
	for _, id := range ids {
		l := w.lane(id)
		if len(l.sent) != 1 || l.model != laneSmall {
			t.Fatalf("not moved: %+v %v", l, w.saved(t))
		}
		l.finish(t0.Add(10 * time.Minute))
	}
	return w
}

var laneReset = t0.Add(48 * time.Hour)

func (w *bbWorld) returned(t *testing.T, id, field string) any {
	t.Helper()
	key, err := state.LaneKey(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	lanes, _ := w.saved(t)["lanes"].(map[string]any)
	l, _ := lanes[state.LaneHash(key, id)].(map[string]any)
	r, _ := l["return"].(map[string]any)
	return r[field]
}

func wentBack(l *bbLane) bool {
	return l.model == laneLarge && l.effort == "medium" && l.permission == "accept-edits" && len(l.sent) == 1
}

func TestBBsOwnRetryIsCancelledJustBeforeALaneMoves(t *testing.T) {
	for _, after := range []string{"error", "idle"} {
		w := newBBWorld(t, "thr_lane")
		l := w.lane("thr_lane")
		l.queued, l.ownRetry = 1, true
		l.onCancel = func(l *bbLane) {
			if len(l.set) != 0 {
				t.Errorf("the model was changed before the cancel: %q", l.set)
			}
			if w.record(t, "thr_lane", "phase") != "changing" || w.dayMoves(t) != 1 {
				t.Errorf("not on record before the cancel: %v", w.saved(t))
			}
			l.status = after
		}
		w.tick(t, t0)
		if l.cancels != 1 || len(l.sent) != 1 || l.model != laneSmall || w.record(t, "thr_lane", "phase") != "moved" {
			t.Fatalf("%s: %+v %v", after, l, w.saved(t))
		}
	}
}

func TestACancelThatIsNotConfirmedMovesNoLaneAndIsNotRepeatedForEver(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l, before := w.lane("thr_lane"), w.sends(t)
	l.queued, l.ownRetry, l.keepRetry = 1, true, true
	w.ticks(t, t0, 11*time.Minute, 6)
	if l.cancels != effortTries || len(l.set) != 0 || len(l.sent) != 0 || w.record(t, "thr_lane", "stays") != "own_retry_queued" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
		t.Fatalf("%d sends and %d moves counted, want one of each", used, w.dayMoves(t))
	}
	for name, c := range map[string]struct {
		cancel func(*bbWorld, *bbLane)
		stays  string
	}{
		"a person's message arrived": {func(_ *bbWorld, l *bbLane) { l.queued = 1 }, "queued"},
		"a turn started":             {func(w *bbWorld, l *bbLane) { l.start(w.bb.now, l.model, l.effort) }, ""},
		"the loop was paused": {func(w *bbWorld, _ *bbLane) {
			control.Update(w.dir, func(f *control.File) { f.Paused = true })
		}, ""},
	} {
		w := newBBWorld(t, "thr_lane")
		l := w.lane("thr_lane")
		l.queued, l.ownRetry = 1, true
		l.onCancel = func(l *bbLane) { c.cancel(w, l) }
		w.ticks(t, t0, 11*time.Minute, 3)
		if l.cancels != 1 || len(l.set) != 0 || len(l.sent) != 0 || w.record(t, "thr_lane", "stays") != c.stays {
			t.Errorf("%s: %+v %v", name, l, w.saved(t))
		}
	}
}

func TestBBsOwnRetryIsNotCancelledOnALaneThatChanged(t *testing.T) {
	for name, change := range map[string]func(*bbWorld, *bbLane){
		"another model":      func(_ *bbWorld, l *bbLane) { l.model = laneTiny },
		"another permission": func(_ *bbWorld, l *bbLane) { l.permission = "full" },
		"a background agent": func(_ *bbWorld, l *bbLane) { l.background = 1 },
		"it asks a person":   func(_ *bbWorld, l *bbLane) { l.pending = true },
		"a second message":   func(_ *bbWorld, l *bbLane) { l.queued = 2 },
	} {
		w := newBBWorld(t, "thr_lane")
		l, changed := w.lane("thr_lane"), false
		l.queued, l.ownRetry = 1, true
		w.bb.after = func(args []string) {
			if !changed && args[1] == "log" && args[2] == l.id {
				changed = true
				change(w, l)
			}
		}
		w.tick(t, t0)
		if !changed || l.cancels != 0 || len(l.set) != 0 || len(l.sent) != 0 {
			t.Errorf("%s: %+v %v", name, l, w.saved(t))
		}
	}
}

func TestACrashAroundTheCancelStillMovesTheLaneOnce(t *testing.T) {
	for _, after := range []string{"error", "idle"} {
		w := newBBWorld(t, "thr_lane")
		l, before := w.lane("thr_lane"), w.sends(t)
		l.queued, l.ownRetry = 1, true
		l.onCancel = func(l *bbLane) { l.status = after }
		for _, c := range w.crashes(t, t0, "thr_lane") {
			if c.name == "charged and not on record" {
				continue
			}
			t.Run(after+" "+c.name, func(t *testing.T) {
				l := w.restore(t, c)
				want := 1
				if w.record(t, "thr_lane", "phase") == "sending" {
					want = len(c.lane.sent)
				}
				w.ticks(t, t0.Add(time.Minute), time.Minute, 4)
				if len(l.sent) != want || len(l.set) != 1 || l.cancels != 1 || l.model != laneSmall {
					t.Fatalf("want %d messages: %+v %v", want, l, w.saved(t))
				}
				if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
					t.Fatalf("%d sends and %d moves counted, want one of each", used, w.dayMoves(t))
				}
			})
		}
	}
}

func TestALaneGoesBackOnceItsLimitHasPassed(t *testing.T) {
	w := movedBBWorld(t, "thr_lane")
	l, sends, moves := w.lane("thr_lane"), w.sends(t), w.dayMoves(t)
	w.tick(t, laneReset.Add(-time.Minute))
	if l.model != laneSmall || w.returned(t, "thr_lane", "stays") != "before_reset" {
		t.Fatalf("before the reset: %+v %v", l, w.saved(t))
	}
	res := w.tick(t, laneReset)
	if !wentBack(l) || !slices.Equal(l.set[1:], []string{laneLarge + " medium"}) || res.LaneMoves == nil || res.LaneMoves.Back != 1 {
		t.Fatalf("%+v %+v %v", l, res.LaneMoves, w.saved(t))
	}
	if w.record(t, "thr_lane", "phase") != "returned" || w.record(t, "thr_lane", "on") != "" || w.sends(t) != sends || w.dayMoves(t) > moves {
		t.Fatalf("%d sends, %v", w.sends(t)-sends, w.saved(t))
	}
	w.ticks(t, laneReset.Add(11*time.Minute), 11*time.Minute, 5)
	if len(l.set) != 2 || len(l.sent) != 1 {
		t.Fatalf("touched again: %+v", l)
	}
}

func TestALaneDoesNotGoBack(t *testing.T) {
	failed := func(w *bbWorld, id string, at time.Time) {
		reg, err := health.Load(w.dir)
		if err != nil {
			panic(err)
		}
		reg.Record(id, probe.Result{At: at, Tier: probe.Exact, ErrorClass: string(decide.ErrRateLimit)})
		if err := reg.Save(w.dir); err != nil {
			panic(err)
		}
	}
	for name, c := range map[string]struct {
		edit func(*bbWorld, *bbLane)
		want string
	}{
		"while a check since the reset failed": {func(w *bbWorld, _ *bbLane) { failed(w, state.Primary, laneReset.Add(time.Second)) }, "still_limited"},
		"while the coordinator is at a limit there": {func(w *bbWorld, _ *bbLane) {
			state.SaveUsageLimit(w.dir, &state.UsageLimit{Target: state.Primary, Provider: "claude-code", ResetsAt: laneReset.Add(time.Hour), ObservedAt: laneReset})
			w.lane("thr_primary").model = laneSmall
			st, err := state.Load(w.dir)
			if err != nil {
				panic(err)
			}
			st.ActiveTarget, st.LastSendAttemptAt = "small", laneReset
			if err := state.Save(w.dir, st); err != nil {
				panic(err)
			}
		}, "still_limited"},
		"while the whole login is at a limit": {func(w *bbWorld, _ *bbLane) {
			w.lane("thr_primary").blocked(laneReset, blockedWindow{"five_hour", laneReset.Add(time.Hour)})
		}, "still_limited"},
		"while another lane's log shows the login at a limit": {func(w *bbWorld, _ *bbLane) {
			other := &bbLane{id: "thr_second", parent: "thr_primary", status: "active", provider: "claude-code", model: laneTiny, effort: "low", permission: "accept-edits"}
			w.bb.threads[other.id] = other
			w.tick(t, laneReset.Add(-time.Hour))
			other.limited(laneReset.Add(-2*time.Minute), blockedWindow{"five_hour", laneReset.Add(2 * time.Hour)})
			w.tick(t, laneReset.Add(-time.Minute))
		}, "still_limited"},
		"while the coordinator is stopped in an error there": {func(w *bbWorld, _ *bbLane) {
			p := w.lane("thr_primary")
			p.start(laneReset, p.model, p.effort)
			p.fail(laneReset, unknownError)
		}, "still_limited"},
		"where the step says stay": {func(w *bbWorld, _ *bbLane) { w.cfg.FallbackSet.Candidates[0].BB.LanesReturn = config.LanesStay }, "return_off"},
		"once the step moves no lanes": {func(w *bbWorld, _ *bbLane) {
			w.cfg.FallbackSet.Candidates[0].BB.Lanes = ""
		}, "return_off"},
		"to a model that left the list": {func(w *bbWorld, _ *bbLane) { w.cfg.Loop.Agent.BB.Model = "example-other" }, "model_not_listed"},
		"while it works":                {func(w *bbWorld, l *bbLane) { l.start(laneReset, l.model, l.effort) }, "not_idle"},
		"while it is stopped in an error": {func(w *bbWorld, l *bbLane) {
			l.start(laneReset, l.model, l.effort)
			l.fail(laneReset, unknownError)
		}, "not_idle"},
		"while a message is queued":      {func(_ *bbWorld, l *bbLane) { l.queued = 1 }, "queued"},
		"while a background agent runs":  {func(_ *bbWorld, l *bbLane) { l.background = 1 }, "busy"},
		"while another loop has it":      {func(w *bbWorld, l *bbLane) { otherLoopSupervises(t, w.world, l.id) }, "other_loop"},
		"when its log cannot be read":    {func(_ *bbWorld, l *bbLane) { l.nolog = true }, "unread"},
		"after a person took its model":  {func(_ *bbWorld, l *bbLane) { l.model = laneTiny }, "changed_by_person"},
		"after a person took its effort": {func(_ *bbWorld, l *bbLane) { l.effort = "low" }, "changed_by_person"},
		"after its permission changed":   {func(_ *bbWorld, l *bbLane) { l.permission = "full" }, "changed_by_person"},
	} {
		t.Run(name, func(t *testing.T) {
			w := movedBBWorld(t, "thr_lane")
			l := w.lane("thr_lane")
			c.edit(w, l)
			was := *l
			w.tick(t, laneReset.Add(time.Minute))
			if len(l.set) != 1 || len(l.sent) != 1 || l.model != was.model || l.effort != was.effort || l.permission != was.permission {
				t.Fatalf("%+v %v", l, w.saved(t))
			}
			if got := w.returned(t, "thr_lane", "stays"); got != c.want {
				t.Fatalf("%v, want %q: %v", got, c.want, w.saved(t))
			}
			if c.want == "changed_by_person" {
				l.model, l.effort, l.permission = laneSmall, "medium", "accept-edits"
				w.ticks(t, laneReset.Add(time.Hour), time.Hour, 4)
				if len(l.set) != 1 || w.record(t, "thr_lane", "phase") != "theirs" {
					t.Fatalf("not left alone for good: %+v %v", l, w.saved(t))
				}
			}
		})
	}
	w := movedBBWorld(t, "thr_lane")
	for _, c := range w.cfg.FallbackSet.Candidates {
		c.BB.Lanes = ""
	}
	w.ticks(t, laneReset.Add(time.Minute), time.Hour, 3)
	if l := w.lane("thr_lane"); len(l.set) != 1 {
		t.Fatalf("with the setting off: %+v", l)
	}
}

func TestALaneThatWasBusyAtItsResetGoesBackWhenItIsIdle(t *testing.T) {
	w := movedBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.start(laneReset, l.model, l.effort)
	w.ticks(t, laneReset, time.Minute, 3)
	if len(l.set) != 1 {
		t.Fatalf("changed while it worked: %+v", l)
	}
	l.finish(laneReset.Add(3 * time.Minute))
	w.tick(t, laneReset.Add(4*time.Minute))
	if !wentBack(l) {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestAStopBeforeOrInTheMiddleOfAReturnChangesNothingMore(t *testing.T) {
	pause := func(w *bbWorld, on bool) { control.Update(w.dir, func(f *control.File) { f.Paused = on }) }
	w := movedBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	w.bb.before = func(args []string) {
		if args[1] == "log" && args[2] == l.id {
			pause(w, true)
		}
	}
	w.tick(t, laneReset)
	if len(l.set) != 1 {
		t.Fatalf("changed after the pause: %+v", l)
	}
	w.bb.before = nil
	w.tick(t, laneReset.Add(time.Minute))
	pause(w, false)
	w.tick(t, laneReset.Add(12*time.Minute))
	if !wentBack(l) {
		t.Fatalf("after the pause: %+v %v", l, w.saved(t))
	}
	w = movedBBWorld(t, "thr_lane")
	l = w.lane("thr_lane")
	w.bb.onUpdate = func(l *bbLane) {
		if len(l.set) == 2 {
			l.effort = "high"
			pause(w, true)
		}
	}
	w.ticks(t, laneReset, time.Minute, 3)
	if len(l.set) != 2 || l.model != laneLarge || l.effort != "high" || w.returned(t, "thr_lane", "open") != true {
		t.Fatalf("in the middle: %+v %v", l, w.saved(t))
	}
	pause(w, false)
	w.tick(t, laneReset.Add(12*time.Minute))
	if !wentBack(l) || len(l.set) != 3 {
		t.Fatalf("after the pause: %+v %v", l, w.saved(t))
	}
}

func TestACrashAtAnyPointOfAReturnEndsOnTheEarlierModel(t *testing.T) {
	w := movedBBWorld(t, "thr_lane")
	sends := w.sends(t)
	for _, c := range w.crashes(t, laneReset, "thr_lane") {
		if c.name == "charged and not on record" {
			continue
		}
		for _, works := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, at work %v", c.name, works), func(t *testing.T) {
				l := w.restore(t, c)
				if works {
					l.start(laneReset, l.model, l.effort)
					w.tick(t, laneReset.Add(time.Minute))
					l.finish(laneReset.Add(2 * time.Minute))
				}
				w.ticks(t, laneReset.Add(12*time.Minute), 11*time.Minute, 3)
				if !wentBack(l) || len(l.set) != 2 || w.sends(t) != sends || w.record(t, "thr_lane", "phase") != "returned" {
					t.Fatalf("%+v %v", l, w.saved(t))
				}
			})
		}
	}
}

func TestALaneLimitedAgainAfterItsReturnMovesDownOnceMore(t *testing.T) {
	w := movedBBWorld(t, "thr_lane", "thr_other")
	l, other := w.lane("thr_lane"), w.lane("thr_other")
	other.start(laneReset.Add(-time.Hour), other.model, other.effort)
	w.tick(t, laneReset)
	if !wentBack(l) {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	again := laneReset.Add(72 * time.Hour)
	l.start(laneReset.Add(time.Minute), l.model, l.effort)
	w.tick(t, laneReset.Add(2*time.Minute))
	l.blocked(laneReset.Add(3*time.Minute), blockedWindow{"seven_day_example", again})
	l.fail(laneReset.Add(3*time.Minute), rateLimitError)
	w.tick(t, laneReset.Add(4*time.Minute))
	if l.model != laneSmall || len(l.sent) != 2 {
		t.Fatalf("not moved down again: %+v %v", l, w.saved(t))
	}
	l.finish(laneReset.Add(5 * time.Minute))
	other.finish(laneReset.Add(5 * time.Minute))
	w.ticks(t, laneReset.Add(6*time.Minute), 4*time.Hour, 17)
	if len(l.set) != 3 || len(l.sent) != 2 || l.model != laneSmall || len(other.set) != 1 {
		t.Fatalf("it went back before the new reset, or another lane ignored it: %+v %+v", l, other)
	}
	w.tick(t, again)
	if l.model != laneLarge || l.effort != "medium" || len(l.set) != 4 || len(l.sent) != 2 || other.model != laneLarge {
		t.Fatalf("after the new reset: %+v %+v %v", l, other, w.saved(t))
	}
}

func TestALimitWithNoResetWaitsForACheckTheLoopMakesAnyway(t *testing.T) {
	w := workingBBWorld(t, "thr_lane")
	w.cfg.Loop.SwitchBack.MinAfter.Duration, w.cfg.Loop.SwitchBack.MaxProbesPerDay = time.Hour, 1
	l, own := w.lane("thr_lane"), w.lane("thr_primary")
	limit := func(at time.Time) {
		l.start(at, l.model, l.effort)
		w.tick(t, at)
		l.fail(at.Add(time.Minute), rateLimitError)
		w.tick(t, at.Add(2*time.Minute))
		if l.model != laneSmall {
			t.Fatalf("%+v %v", l, w.saved(t))
		}
		l.finish(at.Add(3 * time.Minute))
	}
	works := func(at time.Time) {
		own.start(at, own.model, own.effort)
		own.log(at, "turn/completed", `{"providerThreadId":"p1","status":"completed"}`)
	}
	limit(t0)
	probes := len(w.probes)
	works(t0.Add(30 * time.Minute))
	w.tick(t, t0.Add(2*time.Hour))
	if l.model != laneSmall || w.returned(t, "thr_lane", "stays") != "no_check_since" {
		t.Fatalf("on a turn from before the time to wait: %+v %v", l, w.saved(t))
	}
	works(t0.Add(125 * time.Minute))
	w.tick(t, t0.Add(130*time.Minute))
	if l.model != laneLarge || l.effort != "medium" || len(l.set) != 2 || slices.ContainsFunc(w.probes[probes:], func(p string) bool { return strings.HasPrefix(p, state.Primary) }) {
		t.Fatalf("%+v %v %v", l, w.probes, w.saved(t))
	}
	limit(t0.Add(3 * time.Hour))
	works(t0.Add(10 * time.Hour))
	w.tick(t, t0.Add(11*time.Hour))
	if l.model != laneSmall || w.returned(t, "thr_lane", "stays") != "day_cap" {
		t.Fatalf("past the day's cap: %+v %v", l, w.saved(t))
	}
	works(t0.Add(28 * time.Hour))
	w.tick(t, t0.Add(28*time.Hour+time.Minute))
	if l.model != laneLarge {
		t.Fatalf("a day later: %+v %v", l, w.saved(t))
	}
}

func TestReturnsShareTheCapOfOneCheck(t *testing.T) {
	ids := laneIDs(5)
	w := movedBBWorld(t, ids...)
	w.cfg.Loop.Agent.BB.Children = &config.BBChildren{MaxPerCheck: 2}
	back := func() (n int) {
		for _, id := range ids {
			if wentBack(w.lane(id)) {
				n++
			}
		}
		return n
	}
	for i, want := range []int{2, 4, 5} {
		if w.tick(t, laneReset.Add(time.Duration(i)*time.Minute)); back() != want {
			t.Fatalf("check %d: %d, want %d", i, back(), want)
		}
	}
}

func TestAReturnNeverLeavesAHigherEffort(t *testing.T) {
	w := movedBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	w.bb.onUpdate = func(l *bbLane) {
		if l.model == laneLarge {
			l.effort = "high"
		}
	}
	w.ticks(t, laneReset, 11*time.Minute, 5)
	if l.model != laneSmall || l.effort != "medium" || len(l.set) != 1+effortTries+1 || w.returned(t, "thr_lane", "stays") != "change_not_taken" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	w = movedBBWorld(t, "thr_lane")
	l = w.lane("thr_lane")
	l.refuse = true
	w.ticks(t, laneReset, 11*time.Minute, 6)
	if l.model != laneSmall || len(l.set) != 1+effortTries || w.returned(t, "thr_lane", "stays") != "change_not_taken" {
		t.Fatalf("refused: %+v %v", l, w.saved(t))
	}
}

func TestAReturnThatBBRefusedIsTriedAgainADayLater(t *testing.T) {
	w := movedBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.refuse = true
	w.ticks(t, laneReset, 11*time.Minute, 3)
	last := laneReset.Add(22 * time.Minute)
	for _, rested := range []time.Duration{time.Hour, 24*time.Hour - time.Second} {
		w.tick(t, last.Add(rested))
		if len(l.set) != 1+effortTries || w.returned(t, "thr_lane", "stays") != "change_not_taken" {
			t.Fatalf("after %v: %+v %v", rested, l, w.saved(t))
		}
	}
	w.ticks(t, last.Add(24*time.Hour), 11*time.Minute, 5)
	if len(l.set) != 1+2*effortTries || w.returned(t, "thr_lane", "stays") != "change_not_taken" {
		t.Fatalf("the second day: %+v %v", l, w.saved(t))
	}
	l.refuse = false
	w.tick(t, last.Add(49*time.Hour))
	if !wentBack(l) || w.record(t, "thr_lane", "phase") != "returned" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestALaneGoesBackOnlyOnceTheLoopIsInItsOwnConversation(t *testing.T) {
	w := movedBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	w.bb.threads["thr_other"] = &bbLane{id: "thr_other", status: "active", provider: "codex", model: "example-other", effort: "high", permission: "accept-edits"}
	other := config.Candidate{ID: "other", Probe: config.Probe{Kind: "command", Command: []string{"x"}}}
	other.Agent = config.Agent{Adapter: "bb", Provider: "codex", Group: "other", BB: &config.BB{Thread: "thr_other", Model: "example-other", Reasoning: "high"}}
	w.cfg.FallbackSet.Candidates = append(w.cfg.FallbackSet.Candidates, other)
	w.probeOK["other"] = true
	onRoute := func(target, parent string) {
		st, err := state.Load(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		st.ActiveTarget, l.parent = target, parent
		if err := state.Save(w.dir, st); err != nil {
			t.Fatal(err)
		}
	}
	onRoute("other", "thr_other")
	for i := range 4 {
		if res := w.tick(t, laneReset.Add(time.Duration(i)*time.Hour)); res.Target != "other" || len(l.set) != 1 {
			t.Fatalf("on the other conversation: %+v %+v", res, l)
		}
	}
	onRoute(state.Primary, "thr_primary")
	w.ticks(t, laneReset.Add(5*time.Hour), 11*time.Minute, 2)
	if !wentBack(l) {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestALaneThatMovedTwiceGoesBackToTheHighestModelThatIsFree(t *testing.T) {
	for name, c := range map[string]struct {
		second time.Time
		stay   bool
		want   []string
	}{
		"the second limit ends first": {laneReset.Add(-24 * time.Hour), false, []string{laneSmall + " medium", laneLarge + " medium"}},
		"the first limit ends first":  {laneReset.Add(24 * time.Hour), false, []string{laneLarge + " medium"}},
		"the first step says stay":    {laneReset.Add(-24 * time.Hour), true, []string{laneSmall + " medium"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBBWorld(t, "thr_lane")
			w.tick(t, t0)
			l := w.lane("thr_lane")
			w.tick(t, t0.Add(time.Minute))
			l.blocked(t0.Add(2*time.Minute), blockedWindow{"seven_day_example", c.second})
			l.fail(t0.Add(2*time.Minute), rateLimitError)
			w.tick(t, t0.Add(20*time.Minute))
			if l.model != laneTiny || len(l.sent) != 2 {
				t.Fatalf("%+v %v", l, w.saved(t))
			}
			if l.finish(t0.Add(30 * time.Minute)); c.stay {
				w.cfg.FallbackSet.Candidates[0].BB.LanesReturn = config.LanesStay
			}
			w.ticks(t, laneReset.Add(-24*time.Hour), 12*time.Hour, 6)
			if !slices.Equal(l.set[2:], c.want) || len(l.sent) != 2 {
				t.Fatalf("%q, want %q: %v", l.set[2:], c.want, w.saved(t))
			}
		})
	}
}

func TestTheCoordinatorsNextWakeSaysHowManyLanesWentBack(t *testing.T) {
	w := movedBBWorld(t, "thr_lane", "thr_other")
	w.tick(t, laneReset)
	own := w.lane("thr_primary")
	if len(own.sent) != 0 {
		t.Fatalf("a return woke the coordinator: %q", own.sent)
	}
	own.status = "idle"
	w.ticks(t, laneReset.Add(2*time.Hour), 2*time.Hour, 3)
	said := strings.Join(own.sent, "\n")
	if strings.Count(said, "[looptender:lanes-back count=2 from=example-small to=example-large]") != 1 || strings.Contains(said, "lanes-moved") || len(own.sent) < 2 {
		t.Fatalf("%d messages: %s", len(own.sent), said)
	}
}
