package main

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
)

func TestQueuedNudgeHoldAdvice(t *testing.T) {
	for _, tc := range []struct {
		name string
		hung bool
		stop decide.HungStop
	}{
		{"still silent", true, 0},
		{"stopped once", true, decide.HungStopMade},
		{"activity returned", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := decide.Input{
				Control: decide.Control{Enabled: true}, Obs: decide.Observation{State: decide.Active}, InWindow: true, ProgressTracked: true,
				UnchangedFor: 210 * time.Minute, StallAfter: 30 * time.Minute, SinceWake: time.Hour, MinWakeInterval: time.Hour,
				Nudges: 3, MaxNudges: 3, HeldNudges: 2, QueueDeferrals: 1, HungTurn: tc.hung, HungStop: tc.stop,
			}
			d := decide.Decide(in)
			if !d.StallHold || incident.Cause(d.Reason) != incident.QueueStallCause {
				t.Fatalf("hold %+v", d)
			}
			st := &statusOut{}
			st.Control.Note = d.Reason
			st.State.Nudges, st.State.HeldNudges, st.State.QueueDeferrals = in.Nudges, in.HeldNudges, in.QueueDeferrals
			n := dockHoldNeed(st, &dockHold{Cause: incident.Cause(d.Reason)}, false)
			want := "Check the conversation and its queue, then resume or mark the loop finished."
			if tc.hung {
				want = "Retry the turn in BB, or stop the loop and resume it."
			}
			if n.Reason != "No progress after 3 nudge intervals. Skipped 1 because input was queued. Held back 2 because the turn looked hung." || n.Action != want {
				t.Fatalf("%+v", n)
			}
		})
	}
}
