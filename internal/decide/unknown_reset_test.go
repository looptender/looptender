package decide

import (
	"testing"
	"time"
)

func TestALimitWithNoResetTimeHoldsUnlessItCanMove(t *testing.T) {
	m := time.Minute
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		action Action
		reason string
	}{
		{"no fallbacks", func(*Input) {}, AwaitUser, UnknownResetHoldReason},
		{"re-prompts left and backoff passed", func(i *Input) { i.Reprompts, i.SinceLastReprompt = 0, 60*m }, AwaitUser, UnknownResetHoldReason},
		{"failover eligible, nothing confirmed", func(i *Input) { i.Failover = Failover{Eligible: true} }, AwaitUser, UnknownResetHoldReason},
		{"confirmed fallback", func(i *Input) { i.Failover = Failover{Eligible: true, Available: true} }, Handoff, "error: rate_limit"},
		{"confirmed fallback, handoff deferred", func(i *Input) {
			i.Failover, i.HandoffDeferred = Failover{Eligible: true, Available: true}, true
		}, None, HandoffDeferredReason},
		{"a person resumed", func(i *Input) { i.LimitAcknowledged = true }, Reprompt, LimitAcknowledgedReason},
		{"stop", func(i *Input) { i.Control.Stop = true }, None, "stop requested; session not running"},
		{"pause", func(i *Input) { i.Control.Paused = true }, None, "paused"},
		{"already awaiting user", func(i *Input) { i.Control.AwaitingUser = true }, None, "awaiting user"},
		{"network down waits", func(i *Input) { i.NetworkDown = true }, None, NetworkDownReason},
		{"queued message", func(i *Input) { i.Obs.Queued = 1 }, None, "messages already queued after error"},
	} {
		in := base()
		in.Obs.State, in.Obs.ErrorClass, in.Obs.ResetUnknown = Error, ErrRateLimit, true
		tc.mut(&in)
		if d := Decide(in); d.Action != tc.action || d.Reason != tc.reason {
			t.Errorf("%s: got %s (%q), want %s (%q)", tc.name, d.Action, d.Reason, tc.action, tc.reason)
		}
	}
}

func TestALimitWithAResetOrNoFlagKeepsItsRules(t *testing.T) {
	m := time.Minute
	in := base()
	in.Obs.State, in.Obs.ErrorClass = Error, ErrRateLimit
	if d := Decide(in); d.Action != Reprompt {
		t.Fatalf("a rate limit the adapter did not mark is re-prompted as before: %s (%q)", d.Action, d.Reason)
	}
	in = base()
	in.Obs.State, in.Obs.ErrorClass, in.Obs.ResetUnknown = Error, ErrRateLimit, true
	in.Failover = Failover{Eligible: true, ResetIn: 20 * m, WaitIfResetWithin: 30 * m}
	if d := Decide(in); d.Action != None || d.LimitWait != WaitResetSoon {
		t.Fatalf("a known reset is still waited for: %s (%q)", d.Action, d.Reason)
	}
	for _, class := range []ErrorClass{ErrUnknown, ErrRefused, ErrRestricted, ErrAuth} {
		in := base()
		in.Obs.State, in.Obs.ErrorClass, in.Obs.ResetUnknown = Error, class, true
		if d := Decide(in); d.Reason == UnknownResetHoldReason || d.Reason == LimitAcknowledgedReason {
			t.Errorf("%s is not a limit: %s (%q)", class, d.Action, d.Reason)
		}
	}
}
