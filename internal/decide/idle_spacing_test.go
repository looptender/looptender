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
