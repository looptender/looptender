package decide

import (
	"testing"
	"time"
)

func TestPersonClaim(t *testing.T) {
	held := func(i *Input) { i.PersonClaim = PersonClaimHeld }
	for _, tc := range []struct {
		name   string
		claim  PersonClaim
		mut    func(*Input)
		want   Action
		reason string
	}{
		{"no claim wakes an idle session", PersonClaimNone, func(i *Input) {}, Wake, IdleWakeReason},
		{"held withholds the idle wake", PersonClaimHeld, func(i *Input) {}, None, PersonInSessionReason},
		{"unreadable withholds the idle wake", PersonClaimUnreadable, func(i *Input) {}, None, PersonClaimUnreadableReason},
		{"held withholds a reply wake", PersonClaimHeld, func(i *Input) { i.RepliesPending = 1 }, None, PersonInSessionReason},
		{"held withholds a nudge", PersonClaimHeld, func(i *Input) {
			i.Obs.State, i.ProgressTracked, i.UnchangedFor, i.StallAfter, i.MaxNudges = Active, true, time.Hour, time.Minute, 3
		}, None, PersonInSessionReason},
		{"held withholds a re-prompt", PersonClaimHeld, func(i *Input) { i.Obs.State, i.Obs.ErrorClass = Error, ErrOverloaded }, None, PersonInSessionReason},
		{"held withholds a handoff", PersonClaimHeld, func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
			i.Failover = Failover{Eligible: true, Available: true}
		}, None, PersonInSessionReason},
		{"held withholds a switch back", PersonClaimHeld, func(i *Input) { i.SwitchBackReady = true }, None, PersonInSessionReason},
		{"held withholds a lane wake", PersonClaimHeld, func(i *Input) { i.UnannouncedErroredChildren, i.MaxChildErrorNotices = 1, 3 }, None, PersonInSessionReason},
		{"held withholds an observed wake", PersonClaimHeld, func(i *Input) { i.ObservedOnly, i.ObservedWake = true, true }, None, PersonInSessionReason},
		{"stop wins over the claim", PersonClaimHeld, func(i *Input) { i.Control.Stop, i.Obs.State = true, Active }, Stop, "stop requested"},
		{"stop of an idle session", PersonClaimHeld, func(i *Input) { i.Control.Stop = true }, None, "stop requested; session not running"},
		{"pause wins over the claim", PersonClaimHeld, func(i *Input) { i.Control.Paused = true }, None, "paused"},
		{"disabled wins over the claim", PersonClaimHeld, func(i *Input) { i.Control.Enabled = false }, None, "disabled"},
		{"a hold for a person wins over the claim", PersonClaimHeld, func(i *Input) { i.Control.AwaitingUser = true }, None, "awaiting user"},
		{"completed wins over the claim", PersonClaimHeld, func(i *Input) { i.Control.Completed = true }, None, "completed"},
		{"the claim is not a hold", PersonClaimHeld, func(i *Input) { i.DeadlineReached = true }, None, PersonInSessionReason},
	} {
		in := base()
		in.PersonClaim = tc.claim
		tc.mut(&in)
		d := Decide(in)
		if d.Action != tc.want || d.Reason != tc.reason {
			t.Errorf("%s: %+v", tc.name, d)
		}
		if tc.reason != PersonInSessionReason {
			continue
		}
		in.PersonClaim = PersonClaimNone
		if d := Decide(in); d.Action == None || d.Action == AwaitUser && tc.name != "the claim is not a hold" {
			t.Errorf("%s: control without the claim sends nothing: %+v", tc.name, d)
		}
	}
	in := base()
	held(&in)
	if d := Decide(in); d.Action == AwaitUser || d.ReplyWake || d.IdleWake {
		t.Errorf("claim decision marks a hold or a wake: %+v", d)
	}
}
