package decide

import (
	"strings"
	"testing"
	"time"
)

func afterTheReset() Input {
	in := base()
	in.ObservedOnly, in.ObservedWake, in.ObservedReset = true, true, ObservedResetDue
	in.Obs.State, in.Obs.ErrorClass, in.Obs.ResetUnknown = Error, ErrRateLimit, true
	return in
}

func TestOneWakeAfterAnObservedLimitResets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		want   Action
		reason string
	}{
		{"the reset has passed", func(*Input) {}, Wake, LimitResetWakeReason},
		{"failover settings change nothing", func(i *Input) { i.Failover = Failover{Eligible: true, Available: true} }, Wake, LimitResetWakeReason},
		{"damaged wake record", func(i *Input) { i.ObservedReset = ObservedResetUnreadable }, None, "previous wake record cannot be read"},
		{"the wake for this limit is used", func(i *Input) { i.ObservedReset = ObservedResetUsed }, None, "is used; continue the chat yourself"},
		{"no reset was reported", func(i *Input) { i.ObservedReset = ObservedResetNone }, None, "no reported reset time, so no wake is sent for it; continue the chat yourself"},
		{"the reset is ahead", func(i *Input) { i.Failover.ResetIn = time.Hour }, None, "resets in 1h0m0s"},
		{"the loop did not opt in to wakes", func(i *Input) { i.ObservedWake = false }, None, "usage limit"},
		{"refused", func(i *Input) { i.Obs.ErrorClass = ErrRefused }, AwaitUser, ObservedDeclinedReason},
		{"restricted", func(i *Input) { i.Obs.ErrorClass = ErrRestricted }, AwaitUser, RestrictedReason},
		{"restricted and resumed", func(i *Input) { i.Obs.ErrorClass, i.DeclineAcknowledged = ErrRestricted, true }, None, ""},
		{"unknown error", func(i *Input) { i.Obs.ErrorClass = ErrUnknown }, None, "its last turn ended in error"},
		{"auth error", func(i *Input) { i.Obs.ErrorClass = ErrAuth }, AwaitUser, "auth error"},
		{"overloaded", func(i *Input) { i.Obs.ErrorClass = ErrOverloaded }, None, "its last turn ended in error"},
		{"the person continued", func(i *Input) { i.Obs.State, i.Obs.ErrorClass = Active, ErrNone }, None, ""},
		{"stop", func(i *Input) { i.Control.Stop = true }, None, ObservedStopReason},
		{"disabled", func(i *Input) { i.Control.Enabled = false }, None, "disabled"},
		{"pause", func(i *Input) { i.Control.Paused = true }, None, "paused"},
		{"hold", func(i *Input) { i.Control.AwaitingUser = true }, None, "awaiting user"},
		{"completed", func(i *Input) { i.Control.Completed = true }, None, "completed"},
		{"deadline", func(i *Input) { i.DeadlineReached = true }, AwaitUser, "deadline"},
		{"max_sends", func(i *Input) { i.SendLimitReached = true }, AwaitUser, SendLimitReason},
		{"outside the window", func(i *Input) { i.InWindow = false }, None, "outside window"},
		{"network down", func(i *Input) { i.NetworkDown = true }, None, NetworkDownReason},
		{"waiting on a person", func(i *Input) { i.Obs.AwaitingInput = true }, None, "waiting on a person"},
		{"background work", func(i *Input) { i.Obs.Background = 1 }, None, "background work running"},
		{"a child works", func(i *Input) { i.Obs.ActiveChildren = 1 }, None, "child work running"},
		{"children unverified", func(i *Input) { i.Obs.ChildrenUnverified = true }, None, "child status unverified"},
		{"provider restricted", func(i *Input) { i.ProviderRestricted = true }, AwaitUser, ProviderRestrictedReason},
		{"account held", func(i *Input) { i.AccountHeld = true }, AwaitUser, AccountHeldReason},
		{"too soon after the last send", func(i *Input) { i.SinceWake = i.MinWakeInterval - time.Second }, None, LimitResetSpacingReason},
		{"a hold wins over the spacing", func(i *Input) { i.SinceWake, i.AccountHeld = 0, true }, AwaitUser, AccountHeldReason},
		{"an overloaded host starts no notice", func(i *Input) { i.HostOverload = true }, Wake, LimitResetWakeReason},
	} {
		in := afterTheReset()
		tc.mut(&in)
		d := Decide(in)
		if d.Action != tc.want || !strings.Contains(d.Reason, tc.reason) {
			t.Errorf("%s: %s (%q), want %s (%q)", tc.name, d.Action, d.Reason, tc.want, tc.reason)
		}
		if LimitResetWake(d) != (tc.want == Wake) || OrdinaryIdleWake(d) {
			t.Errorf("%s: the wake is not marked as the one for the limit: %+v", tc.name, d)
		}
	}
	d := Decide(afterTheReset())
	if !OrdinaryWake(d) || !CarriesAwayLine(d, afterTheReset()) {
		t.Errorf("the wake does not carry what an ordinary wake carries: %+v", d)
	}
	in := afterTheReset()
	in.ObservedOnly, in.ObservedWake = false, false
	if d := Decide(in); d.LimitResetWake {
		t.Errorf("a target that is not observed gets the wake: %+v", d)
	}
}
