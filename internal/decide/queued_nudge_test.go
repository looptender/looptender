package decide

import (
	"testing"
	"time"
)

func TestBusyQueueWakes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		state          State
		queued, nudges int
		want           Action
	}{
		{"active_empty", Active, 0, 0, Nudge},
		{"active_with_input", Active, 1, 0, None},
		{"active_after_progress_reset", Active, 2, 0, None},
		{"active_another_due", Active, 3, 1, None},
		{"active_exhausted", Active, 3, 3, AwaitUser},
		{"idle_with_input", Idle, 2, 0, None},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			in.Obs = Observation{State: tc.state, Queued: tc.queued}
			in.ProgressTracked = true
			in.StallAfter = 30 * time.Minute
			in.UnchangedFor = time.Hour
			in.MinWakeInterval = time.Hour
			in.SinceWake = time.Hour
			in.MaxNudges = 3
			in.Nudges = tc.nudges
			got := Decide(in)
			if got.Action != tc.want {
				t.Fatalf("got %s (%s), want %s", got.Action, got.Reason, tc.want)
			}
		})
	}
}

func TestQueuedNudgeGates(t *testing.T) {
	due := base()
	due.Obs = Observation{State: Active, Queued: 1}
	due.ProgressTracked = true
	due.UnchangedFor, due.SinceWake = due.StallAfter, due.MinWakeInterval
	due.MaxNudges = 3
	for _, tc := range []struct {
		name   string
		change func(*Input)
		want   Action
		skip   bool
	}{
		{"exact boundary", func(*Input) {}, None, true},
		{"short stall", func(i *Input) { i.UnchangedFor-- }, None, false},
		{"short spacing", func(i *Input) { i.SinceWake-- }, None, false},
		{"outage", func(i *Input) { i.NetworkDown = true }, None, false},
		{"stop", func(i *Input) { i.Control.Stop = true }, Stop, false},
		{"pause", func(i *Input) { i.Control.Paused = true }, None, false},
		{"wake only", func(i *Input) { i.ObservedOnly, i.ObservedWake = true, true }, None, false},
		{"spend hold", func(i *Input) { i.MeteredTurn = &SpendGate{Hold: true, Reason: "example hold"} }, AwaitUser, false},
		{"send cap", func(i *Input) { i.SendLimitReached = true }, AwaitUser, false},
		{"hung stop", func(i *Input) { i.HungTurn, i.HungStop = true, HungStopDue }, None, true},
		{"stall hold", func(i *Input) { i.Nudges, i.QueueDeferrals = 3, 2 }, AwaitUser, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := due
			tc.change(&in)
			got := Decide(in)
			if got.Action != tc.want || got.QueueDeferred != tc.skip || got.HeldNudge || got.StopHungTurn || (got.Reason == QueueDeferredReason) != tc.skip {
				t.Fatalf("decision %+v", got)
			}
		})
	}
	if got := GateAdmission(Admission{Defer: true, Reason: "busy"}, Decide(due)); got.QueueDeferred || got.Action != None || got.Reason != "busy"+AdmissionSuffix {
		t.Fatalf("admission did not defer countdown: %+v", got)
	}
}
