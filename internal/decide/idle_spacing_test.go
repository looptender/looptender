package decide

import (
	"testing"
	"time"
)

func TestIdleSpacingWait(t *testing.T) {
	m := time.Minute
	for _, c := range []struct {
		first, max time.Duration
		n          int
		want       time.Duration
	}{
		{10 * m, 120 * m, 0, 0},
		{10 * m, 120 * m, 1, 10 * m},
		{10 * m, 120 * m, 2, 20 * m},
		{10 * m, 120 * m, 3, 40 * m},
		{10 * m, 120 * m, 4, 80 * m},
		{10 * m, 120 * m, 5, 120 * m},
		{10 * m, 120 * m, 1000000, 120 * m},
		{10 * m, 0, 3, 0},           // off
		{30 * m, 20 * m, 1, 20 * m}, // first above the cap is capped
	} {
		if got := IdleSpacingWait(c.first, c.max, c.n); got != c.want {
			t.Errorf("IdleSpacingWait(%v, %v, %d) = %v, want %v", c.first, c.max, c.n, got, c.want)
		}
	}
}

// spaced is an idle session whose last idle wake, 5 minutes ago, was the
// second in a row after which nothing changed: the next waits 20 minutes.
func spaced() Input {
	in := base()
	in.IdleSpacing = IdleSpacing{First: 10 * time.Minute, Max: 2 * time.Hour, Unchanged: 2, SinceIdleWake: 5 * time.Minute}
	return in
}

func TestIdleSpacingTable(t *testing.T) {
	m := time.Minute
	cases := []struct {
		name string
		mut  func(*Input)
		want Action
		wait IdleWait
	}{
		{"key off: woken at every check as today", func(i *Input) { i.IdleSpacing = IdleSpacing{Unchanged: 9} }, Wake, ""},
		// The case from a live trial: a coordinator idle and waiting on CI,
		// no lanes running, the previous wake's turn ended with nothing to
		// do and no structured fact changed. The next wake is spaced.
		{"idle, no lanes, previous wake's turn ended, nothing changed: spaced", func(i *Input) {
			i.IdleSpacing.Unchanged, i.IdleSpacing.SinceIdleWake = 1, 5*m
		}, None, IdleUnchanged},
		{"spaced until the wait has passed", func(*Input) {}, None, IdleUnchanged},
		{"wakes once the wait has passed", func(i *Input) { i.IdleSpacing.SinceIdleWake = 20 * m }, Wake, ""},
		{"wait grows with each unchanged wake", func(i *Input) { i.IdleSpacing.Unchanged, i.IdleSpacing.SinceIdleWake = 4, 79*m }, None, IdleUnchanged},
		{"wait is capped", func(i *Input) { i.IdleSpacing.Unchanged, i.IdleSpacing.SinceIdleWake = 40, 2*time.Hour }, Wake, ""},
		{"clock set back: the wait counts as passed", func(i *Input) { i.IdleSpacing.SinceIdleWake = -3 * time.Hour }, Wake, ""},
		{"a changed fact resets the spacing", func(i *Input) { i.IdleSpacing.Unchanged = 0 }, Wake, ""},
		{"stop wins", func(i *Input) { i.Control.Stop = true }, None, ""},
		{"pause wins", func(i *Input) { i.Control.Paused = true }, None, ""},
		{"a hold wins", func(i *Input) { i.Control.AwaitingUser = true }, None, ""},
		{"window wins", func(i *Input) { i.InWindow = false }, None, ""},
		{"child work suppression wins", func(i *Input) { i.Obs.ActiveChildren = 1 }, None, ""},
		{"queued messages win", func(i *Input) { i.Obs.Queued = 1 }, None, ""},
		{"network down wins", func(i *Input) { i.NetworkDown = true }, None, ""},
		{"switch-back is not spaced", func(i *Input) { i.SwitchBackReady = true }, SwitchBack, ""},
		{"a child-error notice is not spaced", func(i *Input) {
			i.Obs.ErroredChildren, i.UnannouncedErroredChildren, i.MaxChildErrorNotices = []string{"thr_example_child"}, 1, 3
		}, Wake, ""},
		{"the child-error wake beside running children is not spaced", func(i *Input) {
			i.Obs.ActiveChildren, i.Obs.ErroredChildren, i.UnannouncedErroredChildren, i.MaxChildErrorNotices = 1, []string{"thr_example_child"}, 1, 3
		}, Wake, ""},
		{"an errored session follows the error rules", func(i *Input) { i.Obs.State = Error }, Reprompt, ""},
		{"an active session follows the stall rule", func(i *Input) { i.Obs.State, i.UnchangedFor = Active, 31*m }, Nudge, ""},
		{"the send limit still holds", func(i *Input) { i.SendLimitReached = true }, AwaitUser, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := spaced()
			c.mut(&in)
			got := Decide(in)
			if got.Action != c.want || got.IdleWait != c.wait {
				t.Fatalf("got %+v, want %s %q", got, c.want, c.wait)
			}
			if got.IdleWait != "" && got.Reason != IdleSpacedReason {
				t.Fatalf("reason %q", got.Reason)
			}
			if got.IdleWake != (got.Action == Wake && got.Reason == "idle") {
				t.Fatalf("IdleWake %v on %+v", got.IdleWake, got)
			}
		})
	}
}

func TestReplayIdleSpacing(t *testing.T) {
	m := time.Minute
	t0 := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	first, max := 10*m, 2*time.Hour
	for _, c := range []struct {
		name       string
		r          IdleReplay
		first, max time.Duration
		unchanged  bool
		after      time.Duration // since the replay's last wake
		want       IdleReplay
		spaced     bool
	}{
		{"no wake on record: let through", IdleReplay{}, first, max, true, 0, IdleReplay{LastWakeAt: t0}, false},
		{"a changed fact: let through, count starts over", IdleReplay{LastWakeAt: t0, Unchanged: 4}, first, max, false, 5 * m, IdleReplay{LastWakeAt: t0.Add(5 * m)}, false},
		{"first unchanged wake inside the first wait: would wait", IdleReplay{LastWakeAt: t0}, first, max, true, 5 * m, IdleReplay{LastWakeAt: t0}, true},
		{"just short of the first wait: would wait", IdleReplay{LastWakeAt: t0}, first, max, true, 10*m - 1, IdleReplay{LastWakeAt: t0}, true},
		{"at the first wait: let through and counted", IdleReplay{LastWakeAt: t0}, first, max, true, 10 * m, IdleReplay{LastWakeAt: t0.Add(10 * m), Unchanged: 1}, false},
		{"second unchanged wake waits twice as long", IdleReplay{LastWakeAt: t0, Unchanged: 1}, first, max, true, 15 * m, IdleReplay{LastWakeAt: t0, Unchanged: 1}, true},
		{"second unchanged wake after its wait", IdleReplay{LastWakeAt: t0, Unchanged: 1}, first, max, true, 20 * m, IdleReplay{LastWakeAt: t0.Add(20 * m), Unchanged: 2}, false},
		{"the wait is capped", IdleReplay{LastWakeAt: t0, Unchanged: 40}, first, max, true, 2 * time.Hour, IdleReplay{LastWakeAt: t0.Add(2 * time.Hour), Unchanged: 41}, false},
		{"under the cap: would wait", IdleReplay{LastWakeAt: t0, Unchanged: 40}, first, max, true, 2*time.Hour - m, IdleReplay{LastWakeAt: t0, Unchanged: 40}, true},
		{"clock set back: never a wait", IdleReplay{LastWakeAt: t0, Unchanged: 3}, first, max, true, -3 * time.Hour, IdleReplay{LastWakeAt: t0.Add(-3 * time.Hour), Unchanged: 4}, false},
		{"rule off: never a wait", IdleReplay{LastWakeAt: t0, Unchanged: 3}, first, 0, true, m, IdleReplay{LastWakeAt: t0.Add(m), Unchanged: 4}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, spaced := ReplayIdleSpacing(c.r, c.first, c.max, c.unchanged, c.r.LastWakeAt.Add(c.after))
			if c.r.LastWakeAt.IsZero() {
				got, spaced = ReplayIdleSpacing(c.r, c.first, c.max, c.unchanged, t0)
			}
			if got != c.want || spaced != c.spaced {
				t.Fatalf("got %+v spaced=%v, want %+v spaced=%v", got, spaced, c.want, c.spaced)
			}
		})
	}
}

// The replay agrees with the rule itself. A loop with the rule off is woken
// at every 5-minute check and no wake changes anything, except where changed
// says so. The same timeline is run through Decide with the rule on, keeping
// the record the supervisor keeps: the checks at which Decide spaces the wake
// are exactly the wakes the replay says would have waited.
func TestReplayIdleSpacingMatchesDecide(t *testing.T) {
	m := time.Minute
	t0 := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	first, max := 10*m, 2*time.Hour
	changed := map[int]bool{30: true, 31: true, 70: true} // then 130 quiet checks: the wait reaches its cap
	var replay IdleReplay
	var ruleLast time.Time
	ruleUnchanged := 0
	wouldWait := 0
	capped := false
	for i := 0; i < 200; i++ {
		now := t0.Add(time.Duration(i) * 5 * m)
		var spaced bool
		replay, spaced = ReplayIdleSpacing(replay, first, max, i > 0 && !changed[i], now)

		in := base()
		in.IdleSpacing = IdleSpacing{First: first, Max: max}
		if !ruleLast.IsZero() && !changed[i] {
			in.IdleSpacing.Unchanged, in.IdleSpacing.SinceIdleWake = ruleUnchanged+1, now.Sub(ruleLast)
		}
		d := Decide(in)
		if got := d.IdleWait == IdleUnchanged; got != spaced {
			t.Fatalf("check %d: Decide spaced=%v (%s), replay spaced=%v", i, got, d.Reason, spaced)
		}
		if spaced {
			wouldWait++
			continue
		}
		if d.Action != Wake {
			t.Fatalf("check %d: %+v", i, d)
		}
		capped = capped || (!ruleLast.IsZero() && now.Sub(ruleLast) == max)
		ruleLast, ruleUnchanged = now, in.IdleSpacing.Unchanged
	}
	if wouldWait == 0 || wouldWait == 199 || !capped {
		t.Fatalf("would wait %d of 200, a wake let through at the cap: %v: the timeline proves too little", wouldWait, capped)
	}
}

// held is an idle session, no lane working, whose last three idle wakes in a
// row changed nothing, with hold_after 3 and the wait after the third (40
// minutes) passed: the wake now due is replaced by a hold.
func held() Input {
	in := base()
	in.IdleSpacing = IdleSpacing{First: 10 * time.Minute, Max: 2 * time.Hour, Unchanged: 3, SinceIdleWake: 40 * time.Minute, HoldAfter: 3, Verified: true}
	return in
}

func TestIdleHoldTable(t *testing.T) {
	m := time.Minute
	cases := []struct {
		name string
		mut  func(*Input)
		want Action
		hold bool
		wait IdleWait
	}{
		{"hold_after unchanged wakes and the wait passed: held in place of the wake", func(*Input) {}, AwaitUser, true, ""},
		{"more than hold_after: held", func(i *Input) { i.IdleSpacing.Unchanged, i.IdleSpacing.SinceIdleWake = 9, 2*time.Hour }, AwaitUser, true, ""},
		{"off by default: woken as today", func(i *Input) { i.IdleSpacing.HoldAfter = 0 }, Wake, false, ""},
		{"one short of hold_after: woken", func(i *Input) { i.IdleSpacing.Unchanged, i.IdleSpacing.SinceIdleWake = 2, 20*m }, Wake, false, ""},
		{"a changed fact starts the count over: woken", func(i *Input) { i.IdleSpacing.Unchanged = 0 }, Wake, false, ""},
		{"the wait has not passed: spaced, not held yet", func(i *Input) { i.IdleSpacing.SinceIdleWake = 39 * m }, None, false, IdleUnchanged},
		{"clock set back: the wait counts as passed, held", func(i *Input) { i.IdleSpacing.SinceIdleWake = -3 * time.Hour }, AwaitUser, true, ""},
		{"turn counts or the goal could not be read: never held, woken", func(i *Input) { i.IdleSpacing.Verified = false }, Wake, false, ""},
		{"unverified and the wait not passed: spaced as today", func(i *Input) { i.IdleSpacing.Verified, i.IdleSpacing.SinceIdleWake = false, 5*m }, None, false, IdleUnchanged},
		{"spacing off: the key alone never holds", func(i *Input) { i.IdleSpacing.First, i.IdleSpacing.Max = 0, 0 }, Wake, false, ""},
		{"stop wins", func(i *Input) { i.Control.Stop = true }, None, false, ""},
		{"pause wins", func(i *Input) { i.Control.Paused = true }, None, false, ""},
		{"disabled wins", func(i *Input) { i.Control.Enabled = false }, None, false, ""},
		{"an existing hold wins", func(i *Input) { i.Control.AwaitingUser = true }, None, false, ""},
		{"completion wins", func(i *Input) { i.Control.Completed = true }, None, false, ""},
		{"the deadline hold keeps its own reason", func(i *Input) { i.DeadlineReached = true }, AwaitUser, false, ""},
		{"the send limit keeps its own reason", func(i *Input) { i.SendLimitReached = true }, AwaitUser, false, ""},
		{"a lane waiting on a person keeps its own reason", func(i *Input) { i.Obs.AwaitingChildren = []string{"thr_example_child"} }, AwaitUser, false, ""},
		{"outside the window: nothing", func(i *Input) { i.InWindow = false }, None, false, ""},
		{"a working lane: never held", func(i *Input) { i.Obs.ActiveChildren = 1 }, None, false, ""},
		{"a working lane with an assignment ready: woken for it, never held", func(i *Input) {
			i.Obs.ActiveChildren, i.AssignmentReady, i.SinceWake, i.MinWakeInterval = 1, 1, time.Hour, time.Hour
		}, Wake, false, ""},
		{"background work: nothing", func(i *Input) { i.Obs.Background = 1 }, None, false, ""},
		{"queued messages: nothing", func(i *Input) { i.Obs.Queued = 1 }, None, false, ""},
		{"network down: nothing", func(i *Input) { i.NetworkDown = true }, None, false, ""},
		{"switch-back comes first", func(i *Input) { i.SwitchBackReady = true }, SwitchBack, false, ""},
		{"a child-error notice is a change: woken", func(i *Input) {
			i.Obs.ErroredChildren, i.UnannouncedErroredChildren, i.MaxChildErrorNotices = []string{"thr_example_child"}, 1, 3
		}, Wake, false, ""},
		{"an errored session follows the error rules", func(i *Input) { i.Obs.State = Error }, Reprompt, false, ""},
		{"an active session follows the stall rule", func(i *Input) { i.Obs.State = Active }, None, false, ""},
		{"an unknown state: nothing", func(i *Input) { i.Obs.State = Unknown }, None, false, ""},
		{"an observed-only session is never held", func(i *Input) { i.ObservedOnly = true }, None, false, ""},
		{"an observed session that opted in to wakes is never held: woken as without the key", func(i *Input) { i.ObservedOnly, i.ObservedWake = true, true }, Wake, false, ""},
		{"an observed session with wakes, the wait not passed: spaced as without the key", func(i *Input) {
			i.ObservedOnly, i.ObservedWake, i.IdleSpacing.SinceIdleWake = true, true, 5*m
		}, None, false, IdleUnchanged},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := held()
			c.mut(&in)
			d := Decide(in)
			if d.Action != c.want || d.IdleHold != c.hold || d.IdleWait != c.wait {
				t.Fatalf("got %s hold=%v wait=%q (%s), want %s hold=%v wait=%q", d.Action, d.IdleHold, d.IdleWait, d.Reason, c.want, c.hold, c.wait)
			}
			if c.hold && d.Reason != itoa(in.IdleSpacing.Unchanged)+IdleHoldReason {
				t.Fatalf("reason %q", d.Reason)
			}
			if d.IdleHold && (d.EpisodeSpent || d.IdleWake) {
				t.Fatalf("hold carries more than it should: %+v", d)
			}
		})
	}
}

// The reason says why and what resume does, with the count first.
func TestIdleHoldReasonWording(t *testing.T) {
	want := "3 idle wake(s) in a row changed nothing looptender watches (loop.progress.idle_spacing.hold_after); " +
		"inspect the work, then resume: the session is woken again and the count starts over"
	if d := Decide(held()); d.Reason != want {
		t.Fatalf("reason %q", d.Reason)
	}
}
