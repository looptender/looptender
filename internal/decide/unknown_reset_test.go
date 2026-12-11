package decide

import (
	"testing"
	"time"
)

func TestALimitWithNoResetTimeGetsOneRepromptAnEpisode(t *testing.T) {
	m := time.Minute
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		action Action
		reason string
		spent  bool
	}{
		{"first sight", func(*Input) {}, Reprompt, "error: rate_limit", false},
		{"after its one re-prompt", func(i *Input) { i.Reprompts, i.SinceLastReprompt = 1, 60*m }, AwaitUser, UnknownResetHoldReason, true},
		{"after its one re-prompt, within backoff", func(i *Input) { i.Reprompts, i.SinceLastReprompt = 1, m }, AwaitUser, UnknownResetHoldReason, true},
		{"re-prompts disabled", func(i *Input) { i.MaxReprompts = 0 }, AwaitUser, "error persisted after re-prompts", true},
		{"failover eligible, nothing confirmed", func(i *Input) { i.Reprompts, i.Failover = 1, Failover{Eligible: true} }, AwaitUser, UnknownResetHoldReason, true},
		{"confirmed fallback", func(i *Input) { i.Failover = Failover{Eligible: true, Available: true} }, Handoff, "error: rate_limit", false},
		{"confirmed fallback after a re-prompt", func(i *Input) { i.Reprompts, i.Failover = 1, Failover{Eligible: true, Available: true} }, Handoff, "error: rate_limit", false},
		{"confirmed fallback, handoff deferred", func(i *Input) {
			i.Failover, i.HandoffDeferred = Failover{Eligible: true, Available: true}, true
		}, None, HandoffDeferredReason, false},
		{"stop", func(i *Input) { i.Control.Stop = true }, None, "stop requested; session not running", false},
		{"pause", func(i *Input) { i.Control.Paused = true }, None, "paused", false},
		{"already awaiting user", func(i *Input) { i.Control.AwaitingUser = true }, None, "awaiting user", false},
		{"network down waits", func(i *Input) { i.NetworkDown = true }, None, NetworkDownReason, false},
		{"queued message", func(i *Input) { i.Obs.Queued = 1 }, None, "messages already queued after error", false},
	} {
		in := base()
		in.Obs.State, in.Obs.ErrorClass, in.Obs.ResetUnknown = Error, ErrRateLimit, true
		tc.mut(&in)
		if d := Decide(in); d.Action != tc.action || d.Reason != tc.reason || d.EpisodeSpent != tc.spent {
			t.Errorf("%s: got %s (%q, spent %v), want %s (%q)", tc.name, d.Action, d.Reason, d.EpisodeSpent, tc.action, tc.reason)
		}
	}
}

func TestALimitWithAResetOrNoFlagKeepsItsRules(t *testing.T) {
	m := time.Minute
	in := base()
	in.Obs.State, in.Obs.ErrorClass = Error, ErrRateLimit
	in.Reprompts, in.SinceLastReprompt = 1, 60*m
	if d := Decide(in); d.Action != Reprompt {
		t.Fatalf("a rate limit the adapter did not mark keeps errors.max_reprompts: %s (%q)", d.Action, d.Reason)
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
		in.Reprompts, in.SinceLastReprompt = 1, 60*m
		if d := Decide(in); d.Reason == UnknownResetHoldReason {
			t.Errorf("%s is not a limit: %s (%q)", class, d.Action, d.Reason)
		}
	}
}
