package decide

import (
	"testing"
	"time"
)

// A finished Looptender lane changes the decision only into its own wake,
// and only where an idle wake is otherwise allowed. Every hold, limit and
// gate that stops a wake stops it; a rejected notice is capped. Checked over
// the full input enumeration.
func TestLaneSettledWakeOnlyWhereAWakeIsAllowed(t *testing.T) {
	controls := []Control{
		{Enabled: true}, {}, {Enabled: true, Paused: true}, {Enabled: true, Stop: true},
		{Enabled: true, AwaitingUser: true}, {Enabled: true, Completed: true},
	}
	wakes, failures := 0, 0
	boundInputs(func(in Input) {
		in.MaxLaneNotices = 3
		for _, control := range controls {
			for _, since := range []time.Duration{2 * time.Hour, 10 * time.Minute} {
				in.Control, in.SinceWake = control, since
				in.UnannouncedLanes, in.LaneNoticeAttempts = 0, 0
				plain := Decide(in)
				if plain.LaneSettledWake {
					t.Fatalf("lane wake without a finished lane: %+v", in)
				}
				for _, attempts := range []int{0, 2, 3} {
					in.UnannouncedLanes, in.LaneNoticeAttempts = 1, attempts
					got := Decide(in)
					if got == plain {
						continue
					}
					allowed := attempts < 3 && control == (Control{Enabled: true}) && in.Obs.State == Idle && in.InWindow &&
						!in.Obs.ChildrenUnverified && !in.Obs.RetryUnverified && !in.Obs.Retrying &&
						in.Obs.Queued == 0 && in.Obs.Background == 0 && since >= in.MinWakeInterval
					want := Decision{Action: Wake, Reason: LaneSettledWakeReason, LaneSettledWake: true}
					if (got != want || !allowed) && failures < 5 {
						failures++
						t.Errorf("got %+v, plain %+v, allowed %v, for %+v", got, plain, allowed, in)
					}
					wakes++
				}
			}
		}
	})
	if wakes == 0 {
		t.Fatal("the enumeration never reached a lane wake")
	}
}

func TestLaneSettledWakeCases(t *testing.T) {
	idle := func() Input {
		in := base()
		in.Obs.State = Idle
		in.MaxLaneNotices = 3
		in.UnannouncedLanes = 1
		return in
	}
	running := idle()
	running.Obs.ActiveChildren = 1
	capped := idle()
	capped.LaneNoticeAttempts = 3
	paused := idle()
	paused.Control.Paused = true
	busy := idle()
	busy.Obs.State = Active
	for name, c := range map[string]struct {
		in   Input
		wake bool
	}{
		"idle parent, no other lanes":  {idle(), true},
		"idle parent, other lanes run": {running, true},
		"notice given up":              {capped, false},
		"paused":                       {paused, false},
		"parent mid-turn":              {busy, false},
	} {
		if got := Decide(c.in).LaneSettledWake; got != c.wake {
			t.Errorf("%s: lane wake %v, want %v (%+v)", name, got, c.wake, Decide(c.in))
		}
	}
}
