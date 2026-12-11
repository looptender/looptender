package decide

import (
	"strings"
	"testing"
)

func TestNoProgressPrecedence(t *testing.T) {
	for _, state := range []State{Idle, Active, Pending, Error, Unknown, Stopping} {
		t.Run(string(state), func(t *testing.T) {
			in := Input{Control: Control{Enabled: true}, Obs: Observation{State: state}, NoProgressReached: true}
			if got := Decide(in); got.Action != AwaitUser {
				t.Fatalf("no progress: %+v", got)
			}
			for _, hold := range []Control{{}, {Enabled: true, Paused: true}, {Enabled: true, Completed: true}, {Enabled: true, AwaitingUser: true}, {Enabled: true, Stop: true}} {
				in.Control = hold
				got := Decide(in)
				want := None
				if hold.Stop && (state == Active || state == Pending) {
					want = Stop
				}
				if got.Action != want {
					t.Fatalf("hold %+v: %+v", hold, got)
				}
			}
		})
	}
}

func TestNoProgressReasonNamesLanesWhenCounted(t *testing.T) {
	in := Input{Control: Control{Enabled: true}, Obs: Observation{State: Idle}, NoProgressReached: true}
	if got := Decide(in); got.Action != AwaitUser || strings.Contains(got.Reason, "lane") {
		t.Fatalf("git only: %+v", got)
	}
	in.LanesTracked = true
	got := Decide(in)
	if got.Action != AwaitUser || got.Reason != NoLaneProgressReason || !strings.HasPrefix(got.Reason, "no Git progress within ") {
		t.Fatalf("lanes: %+v", got)
	}
	in.LaneExtensionsOut = true
	if got := Decide(in); got.Reason != LaneExtensionsSpentReason || !strings.HasPrefix(got.Reason, "no Git progress within ") {
		t.Fatalf("spent: %+v", got)
	}
	in.LanesTracked, in.NoProgressReached = true, false
	if got := Decide(in); got.Action == AwaitUser {
		t.Fatalf("lanes tracked alone held: %+v", got)
	}
}
