package supervise

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/state"
)

func (w *bbWorld) noSteps(t *testing.T) {
	t.Helper()
	w.probeOK = nil
	if err := (&health.Registry{}).Save(w.dir); err != nil {
		t.Fatal(err)
	}
}

func waitingBBWorld(t *testing.T) (*bbWorld, *bbLane) {
	t.Helper()
	w := newBBWorld(t, "thr_lane")
	w.noSteps(t)
	w.tick(t, t0)
	l := w.lane("thr_lane")
	if w.untouched(t, "before the reset", l.id); w.record(t, l.id, "stays") != "steps_not_ready" {
		t.Fatalf("%v", w.saved(t))
	}
	return w, l
}

func limitedOnAStep(t *testing.T) (*bbWorld, *bbLane) {
	t.Helper()
	w := movedBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.start(laneReset.Add(-10*time.Minute), l.model, l.effort)
	w.tick(t, laneReset.Add(-9*time.Minute))
	l.blocked(laneReset.Add(time.Minute), blockedWindow{"seven_day_example", laneReset.Add(30 * time.Hour)})
	l.fail(laneReset.Add(time.Minute), rateLimitError)
	return w, l
}

func (w *bbWorld) onceRead(id string, change func()) *bool {
	done := false
	w.bb.after = func(args []string) {
		if !done && args[1] == "log" && args[2] == id {
			done = true
			change()
		}
	}
	return &done
}

func TestALaneWithNoStepReadyGoesOnOnceItsLimitHasReset(t *testing.T) {
	w, l := waitingBBWorld(t)
	before := w.sends(t)
	w.tick(t, laneReset.Add(time.Minute))
	if w.untouched(t, "right after the reset", l.id); w.record(t, l.id, "stays") != "settling" {
		t.Fatalf("%v", w.saved(t))
	}
	res := w.tick(t, laneReset.Add(12*time.Minute))
	if !slices.Equal(l.sent, []string{"Please continue."}) || len(l.set) != 0 || w.record(t, l.id, "phase") != "continued" || res.LaneMoves == nil || res.LaneMoves.GoesOn != 1 {
		t.Fatalf("%+v %+v %v", l, res.LaneMoves, w.saved(t))
	}
	if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
		t.Fatalf("%d sends and %d moves counted, want one of each", used, w.dayMoves(t))
	}
	w.ticks(t, laneReset.Add(24*time.Minute), 11*time.Minute, 3)
	if len(l.sent) != 1 {
		t.Fatalf("told while it works: %+v", l)
	}
	l.blocked(laneReset.Add(time.Hour), blockedWindow{"seven_day_example", laneReset.Add(5 * time.Hour)})
	l.fail(laneReset.Add(time.Hour), rateLimitError)
	w.ticks(t, laneReset.Add(61*time.Minute), 30*time.Minute, 7)
	if len(l.sent) != 1 {
		t.Fatalf("told before the new reset: %+v", l)
	}
	w.ticks(t, laneReset.Add(303*time.Minute), 11*time.Minute, 2)
	if len(l.sent) != 2 || len(l.set) != 0 {
		t.Fatalf("another failed turn gets its own message: %+v %v", l, w.saved(t))
	}
}

func TestALaneThatFailedOnAStepGoesOnAtItsEarlierModel(t *testing.T) {
	w, l := limitedOnAStep(t)
	before := w.sends(t)
	res := w.tick(t, laneReset.Add(5*time.Minute))
	if l.model != laneLarge || l.effort != "medium" || len(l.set) != 2 || len(l.sent) != 2 || l.sent[1] != "Please continue." || res.LaneMoves == nil || res.LaneMoves.Back != 1 {
		t.Fatalf("%+v %+v %v", l, res.LaneMoves, w.saved(t))
	}
	if w.record(t, l.id, "phase") != "returned" || w.record(t, l.id, "on") != "" || w.returned(t, l.id, "goesOn") != true || w.sends(t)-before != 1 {
		t.Fatalf("%v", w.saved(t))
	}
	l.blocked(laneReset.Add(time.Hour), blockedWindow{"seven_day_example", laneReset.Add(50 * time.Hour)})
	l.fail(laneReset.Add(time.Hour), rateLimitError)
	w.tick(t, laneReset.Add(61*time.Minute))
	if l.model != laneTiny || len(l.sent) != 3 {
		t.Fatalf("both models above are at a limit now: %+v %v", l, w.saved(t))
	}
}

func TestAStepThatSaysStayOnlyEndsTheWayUp(t *testing.T) {
	w, l := limitedOnAStep(t)
	w.cfg.FallbackSet.Candidates[0].BB.LanesReturn = config.LanesStay
	w.tick(t, laneReset.Add(5*time.Minute))
	if l.model != laneTiny || len(l.sent) != 2 {
		t.Fatalf("not the next step: %+v %v", l, w.saved(t))
	}
	w, l = limitedOnAStep(t)
	w.cfg.FallbackSet.Candidates[0].BB.LanesReturn = config.LanesStay
	w.cfg.FallbackSet.Candidates[1].Disabled = true
	w.tick(t, laneReset.Add(5*time.Minute))
	if l.model != laneSmall || len(l.sent) != 1 {
		t.Fatalf("before its reset: %+v %v", l, w.saved(t))
	}
	w.tick(t, laneReset.Add(30*time.Hour+5*time.Minute))
	if l.model != laneSmall || len(l.sent) != 2 || len(l.set) != 1 || w.record(t, l.id, "phase") != "continued" || w.record(t, l.id, "on") != laneSmall {
		t.Fatalf("after it: %+v %v", l, w.saved(t))
	}
}

func TestBBsOwnRetryIsCancelledBeforeALaneGoesOnAtItsEarlierModel(t *testing.T) {
	w, l := limitedOnAStep(t)
	l.queued, l.ownRetry = 1, true
	w.tick(t, laneReset.Add(5*time.Minute))
	if l.cancels != 1 || l.model != laneLarge || len(l.sent) != 2 {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestALaneIsNotToldToGoOn(t *testing.T) {
	at := laneReset.Add(12 * time.Minute)
	for name, c := range map[string]struct {
		edit func(*testing.T, *bbWorld, *bbLane)
		want string
	}{
		"while BB has its own retry queued": {func(_ *testing.T, _ *bbWorld, l *bbLane) { l.queued, l.ownRetry = 1, true }, "own_retry_queued"},
		"when BB queues its own retry after the lane was read": {func(_ *testing.T, w *bbWorld, l *bbLane) {
			w.onceRead(l.id, func() { l.queued, l.ownRetry = 1, true })
		}, "queued"},
		"when a person's message arrives after the lane was read": {func(_ *testing.T, w *bbWorld, l *bbLane) {
			w.onceRead(l.id, func() { l.queued = 1 })
		}, "queued"},
		"when somebody started it again": {func(_ *testing.T, _ *bbWorld, l *bbLane) { l.start(at, l.model, l.effort) }, ""},
		"when somebody starts it after it was read": {func(_ *testing.T, w *bbWorld, l *bbLane) {
			w.onceRead(l.id, func() { l.start(at, l.model, l.effort) })
		}, "not_at_limit"},
		"when something was asked of it since": {func(_ *testing.T, _ *bbWorld, l *bbLane) { l.request(laneReset, l.model, l.effort) }, "turn_unread"},
		"when a person changed its model":      {func(_ *testing.T, _ *bbWorld, l *bbLane) { l.model = laneTiny }, "model_changed"},
		"when a person changed its effort":     {func(_ *testing.T, _ *bbWorld, l *bbLane) { l.effort = "high" }, "model_changed"},
		"when its model left the list":         {func(_ *testing.T, w *bbWorld, _ *bbLane) { w.cfg.Loop.Agent.BB.Model = "example-other" }, "model_not_listed"},
		"when a later turn ended in a refusal": {func(_ *testing.T, _ *bbWorld, l *bbLane) {
			l.start(laneReset, l.model, l.effort)
			l.fail(laneReset, refusalError)
		}, "not_at_limit"},
		"when a later turn ended in no known way": {func(_ *testing.T, _ *bbWorld, l *bbLane) {
			l.start(laneReset, l.model, l.effort)
			l.fail(laneReset, unknownError)
		}, "not_at_limit"},
		"while the coordinator's log shows that model at a limit": {func(_ *testing.T, w *bbWorld, _ *bbLane) {
			w.lane("thr_primary").blocked(laneReset, blockedWindow{"five_hour", laneReset.Add(time.Hour)})
		}, "still_limited"},
		"with few messages left": {func(_ *testing.T, w *bbWorld, _ *bbLane) {
			used, _ := state.LoadSends(w.dir)
			w.cfg.Loop.Limits.MaxSends = used + 2
		}, "send_allowance"},
		"while another loop has it": {func(t *testing.T, w *bbWorld, l *bbLane) { otherLoopSupervises(t, w.world, l.id) }, "other_loop"},
		"while the loop is paused": {func(_ *testing.T, w *bbWorld, _ *bbLane) {
			control.Update(w.dir, func(f *control.File) { f.Paused = true })
		}, "steps_not_ready"},
		"when the loop is paused after it was read": {func(_ *testing.T, w *bbWorld, l *bbLane) {
			w.onceRead(l.id, func() { control.Update(w.dir, func(f *control.File) { f.Paused = true }) })
		}, "steps_not_ready"},
	} {
		t.Run(name, func(t *testing.T) {
			w, l := waitingBBWorld(t)
			c.edit(t, w, l)
			w.tick(t, at)
			w.untouched(t, name, l.id)
			if got := w.record(t, l.id, "stays"); got != c.want {
				t.Fatalf("%q, want %q: %v", got, c.want, w.saved(t))
			}
		})
	}
}

func TestALaneWhoseLimitHasResetGoesOnWhereItIsAlsoWhenAStepIsReady(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	w.tick(t, laneReset.Add(-10*time.Minute))
	if w.untouched(t, "shortly before the reset", l.id); w.record(t, l.id, "stays") != "resets_soon" {
		t.Fatalf("%v", w.saved(t))
	}
	w.tick(t, laneReset.Add(12*time.Minute))
	if len(l.sent) != 1 || len(l.set) != 0 || l.model != laneLarge || w.record(t, l.id, "phase") != "continued" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	l.blocked(laneReset.Add(20*time.Minute), blockedWindow{"seven_day_example", laneReset.Add(48 * time.Hour)})
	l.fail(laneReset.Add(20*time.Minute), rateLimitError)
	w.tick(t, laneReset.Add(31*time.Minute))
	if len(l.sent) != 2 || l.model != laneSmall {
		t.Fatalf("at the limit again, with a step ready: %+v %v", l, w.saved(t))
	}
}

func TestBBsRetryThatComesLateIsNotFollowedByOurMessage(t *testing.T) {
	w, l := waitingBBWorld(t)
	at := laneReset.Add(12 * time.Minute)
	read := w.onceRead(l.id, func() { l.queued, l.ownRetry = 1, true })
	w.tick(t, at)
	if w.untouched(t, "with the retry queued", l.id); !*read || l.cancels != 0 {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	w.bb.after = nil
	l.queued, l.ownRetry = 0, false
	l.start(at.Add(time.Minute), l.model, l.effort)
	w.ticks(t, at.Add(2*time.Minute), 11*time.Minute, 3)
	l.finish(at.Add(40 * time.Minute))
	w.ticks(t, at.Add(41*time.Minute), 11*time.Minute, 3)
	w.untouched(t, "after BB went on with it", l.id)
}

func TestAMessageToGoOnIsNeverRepeatedWhenItMayHaveArrived(t *testing.T) {
	w, l := waitingBBWorld(t)
	l.tellErr = errors.New("example")
	w.ticks(t, laneReset.Add(12*time.Minute), time.Hour, 4)
	if len(l.sent) != 1 || len(l.set) != 0 || w.record(t, l.id, "phase") != "unknown" || w.record(t, l.id, "stays") != "unknown_outcome" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	w, l = limitedOnAStep(t)
	l.tellErr = errors.New("example")
	w.ticks(t, laneReset.Add(5*time.Minute), time.Hour, 4)
	if len(l.sent) != 2 || l.model != laneLarge || w.record(t, l.id, "phase") != "unknown" {
		t.Fatalf("on the way up: %+v %v", l, w.saved(t))
	}
}

func TestAMessageToGoOnThatWasNotTakenIsTriedThreeTimesForOneCharge(t *testing.T) {
	w, l := waitingBBWorld(t)
	before := w.sends(t)
	l.tellErr = adapter.ErrNotStarted{Reason: "example"}
	w.ticks(t, laneReset.Add(12*time.Minute), time.Hour, 6)
	if len(l.sent) != effortTries || w.record(t, l.id, "stays") != "not_told" || w.sends(t)-before != 1 || w.dayMoves(t) != 1 {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestACrashAroundTheMessageToGoOnSendsItOnceAtMost(t *testing.T) {
	w, l := waitingBBWorld(t)
	before := w.sends(t)
	stops, _ := w.stops(t, laneReset.Add(12*time.Minute), l.id)
	told := 0
	for _, c := range stops {
		t.Run(c.name, func(t *testing.T) {
			l := w.restore(t, c)
			sending := w.record(t, l.id, "phase") == "sending"
			w.ticks(t, laneReset.Add(24*time.Minute), 11*time.Minute, 4)
			want := 1
			if sending {
				told++
				want = len(c.lane.sent)
			}
			if len(l.sent) != want || len(l.set) != 0 || w.sends(t)-before != 1 || w.dayMoves(t) != 1 {
				t.Fatalf("want %d messages: %+v %v", want, l, w.saved(t))
			}
		})
	}
	if told < 2 {
		t.Fatalf("%d stops with the message on record, want one before it and one after", told)
	}
}

func TestACrashOnTheWayUpSendsAndChargesOnce(t *testing.T) {
	w, l := limitedOnAStep(t)
	before, moves := w.sends(t), w.dayMoves(t)
	for _, c := range w.crashes(t, laneReset.Add(5*time.Minute), l.id) {
		t.Run(c.name, func(t *testing.T) {
			l := w.restore(t, c)
			want := 2
			if w.record(t, l.id, "phase") == "sending" {
				want = len(c.lane.sent)
			}
			w.ticks(t, laneReset.Add(16*time.Minute), time.Minute, 4)
			if len(l.sent) != want || l.model != laneLarge || l.effort != "medium" || w.sends(t)-before != 1 || w.dayMoves(t) > moves+1 {
				t.Fatalf("want %d messages: %+v %v", want, l, w.saved(t))
			}
		})
	}
}

func TestTheWayUpNeverLeavesAHigherEffort(t *testing.T) {
	w, l := limitedOnAStep(t)
	w.noSteps(t)
	w.bb.onUpdate = func(l *bbLane) {
		if l.model == laneLarge {
			l.effort = "high"
		}
	}
	w.ticks(t, laneReset.Add(5*time.Minute), 11*time.Minute, 6)
	if l.model != laneSmall || l.effort != "medium" || len(l.sent) != 1 {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestALimitWithNoResetNeedsAProofBeforeTheLaneGoesOn(t *testing.T) {
	w := workingBBWorld(t, "thr_lane")
	w.cfg.Loop.SwitchBack.MinAfter.Duration, w.cfg.Loop.SwitchBack.MaxProbesPerDay = time.Hour, 1
	w.noSteps(t)
	l, own := w.lane("thr_lane"), w.lane("thr_primary")
	works := func(at time.Time) {
		own.start(at, own.model, own.effort)
		own.log(at, "turn/completed", `{"providerThreadId":"p1","status":"completed"}`)
	}
	l.start(t0, l.model, l.effort)
	w.tick(t, t0)
	l.fail(t0.Add(time.Minute), rateLimitError)
	works(t0.Add(30 * time.Minute))
	w.tick(t, t0.Add(2*time.Hour))
	w.untouched(t, "on a turn from before the time to wait", l.id)
	works(t0.Add(125 * time.Minute))
	w.tick(t, t0.Add(130*time.Minute))
	if len(l.sent) != 1 || len(l.set) != 0 || w.returned(t, l.id, "inDay") != 1.0 {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	l.fail(t0.Add(131*time.Minute), rateLimitError)
	works(t0.Add(10 * time.Hour))
	w.tick(t, t0.Add(11*time.Hour))
	if len(l.sent) != 1 {
		t.Fatalf("past the day's cap: %+v %v", l, w.saved(t))
	}
}

func TestALaneDoesNotGoOnWhileTheLoopIsOnAnotherProvider(t *testing.T) {
	for name, world := range map[string]func(*testing.T) (*bbWorld, *bbLane){"on its model": waitingBBWorld, "on its earlier model": limitedOnAStep} {
		w, l := world(t)
		set, sent := len(l.set), len(l.sent)
		w.bb.threads["thr_other"] = &bbLane{id: "thr_other", status: "active", provider: "codex", model: "example-other", effort: "high", permission: "accept-edits"}
		other := config.Candidate{ID: "other", Probe: config.Probe{Kind: "command", Command: []string{"x"}}}
		other.Agent = config.Agent{Adapter: "bb", Provider: "codex", Group: "other", BB: &config.BB{Thread: "thr_other", Model: "example-other", Reasoning: "high"}}
		w.cfg.FallbackSet.Candidates = append(w.cfg.FallbackSet.Candidates, other)
		if w.probeOK == nil {
			w.probeOK = map[string]bool{}
		}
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
		w.ticks(t, laneReset.Add(12*time.Minute), 11*time.Minute, 3)
		if len(l.set) != set || len(l.sent) != sent {
			t.Fatalf("%s: %+v", name, l)
		}
		onRoute(state.Primary, "thr_primary")
		w.ticks(t, laneReset.Add(time.Hour), 11*time.Minute, 2)
		if len(l.sent) != sent+1 || l.model != laneLarge {
			t.Fatalf("%s, once the loop is back: %+v %v", name, l, w.saved(t))
		}
	}
}

func TestTheCoordinatorIsToldOnceThatALaneGoesOn(t *testing.T) {
	for want, world := range map[string]func(*testing.T) (*bbWorld, *bbLane){
		"[looptender:lanes-continued count=1 from=example-large to=example-large]": waitingBBWorld,
		"[looptender:lanes-continued count=1 from=example-small to=example-large]": limitedOnAStep,
	} {
		w, l := world(t)
		w.tick(t, laneReset.Add(12*time.Minute))
		own := w.lane("thr_primary")
		own.status = "idle"
		l.finish(laneReset.Add(time.Hour))
		w.ticks(t, laneReset.Add(2*time.Hour), 2*time.Hour, 3)
		if said := strings.Join(own.sent, "\n"); strings.Count(said, want) != 1 || strings.Contains(said, "lanes-back") {
			t.Fatalf("lacks %q: %s", want, said)
		}
	}
}

func TestALaneWithBBsRetryQueuedIsNotEvenCounted(t *testing.T) {
	w, l := waitingBBWorld(t)
	before := w.sends(t)
	l.queued, l.ownRetry = 1, true
	w.ticks(t, laneReset.Add(12*time.Minute), 11*time.Minute, 3)
	if w.untouched(t, "with the retry queued", l.id); w.sends(t) != before || l.cancels != 0 {
		t.Fatalf("%d sends counted: %+v %v", w.sends(t)-before, l, w.saved(t))
	}
}

func TestBBsRetryQueuedDuringACrashStopsTheMessageToGoOn(t *testing.T) {
	w, l := waitingBBWorld(t)
	stops, _ := w.stops(t, laneReset.Add(12*time.Minute), l.id)
	tried := 0
	for _, c := range stops {
		l := w.restore(t, c)
		if w.record(t, l.id, "phase") != "changing" {
			continue
		}
		tried++
		l.queued, l.ownRetry = 1, true
		w.ticks(t, laneReset.Add(24*time.Minute), 11*time.Minute, 3)
		if len(l.sent) != 0 || len(l.set) != 0 || l.cancels != 0 {
			t.Fatalf("%s: %+v %v", c.name, l, w.saved(t))
		}
	}
	if tried == 0 {
		t.Fatal("no stop between the record and the message")
	}
}

func TestALaneToldToGoOnIsNotToldAgainWhileNoNewTurnShows(t *testing.T) {
	w, l := waitingBBWorld(t)
	l.unlogged = true
	w.ticks(t, laneReset.Add(12*time.Minute), time.Hour, 5)
	if len(l.sent) != 1 || w.record(t, l.id, "phase") != "continued" || w.record(t, l.id, "stays") != "already_moved" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestALaneAPersonChangedOnItsStepDoesNotGoUp(t *testing.T) {
	w := movedBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.effort = "low"
	l.start(laneReset.Add(-10*time.Minute), l.model, l.effort)
	w.tick(t, laneReset.Add(-9*time.Minute))
	l.blocked(laneReset.Add(time.Minute), blockedWindow{"seven_day_example", laneReset.Add(30 * time.Hour)})
	l.fail(laneReset.Add(time.Minute), rateLimitError)
	w.ticks(t, laneReset.Add(5*time.Minute), 11*time.Minute, 3)
	if l.model == laneLarge || l.effort != "low" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestAWayUpThatIsNoLongerAllowedIsUndone(t *testing.T) {
	w, l := limitedOnAStep(t)
	w.bb.onUpdate = func(*bbLane) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) }
	w.tick(t, laneReset.Add(5*time.Minute))
	if l.model != laneLarge || len(l.sent) != 1 {
		t.Fatalf("not held in the middle: %+v %v", l, w.saved(t))
	}
	w.bb.onUpdate = nil
	w.cfg.FallbackSet.Candidates[0].BB.LanesReturn = config.LanesStay
	control.Update(w.dir, func(f *control.File) { f.Paused = false })
	w.tick(t, laneReset.Add(6*time.Minute))
	if l.model != laneSmall || l.effort != "medium" || len(l.sent) != 1 {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}
