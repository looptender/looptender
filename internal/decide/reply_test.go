package decide

import (
	"testing"
	"time"
)

func TestReplyWake(t *testing.T) {
	waiting := func(i *Input) { i.RepliesPending = 1 }
	for _, tc := range []struct {
		name  string
		mut   func(*Input)
		want  Action
		reply bool
	}{
		{"idle with a reply wakes with it", func(i *Input) {}, Wake, true},
		{"woken a minute ago still gets the reply", func(i *Input) { i.SinceWake = time.Minute }, Wake, true},
		{"no reply is an ordinary wake", func(i *Input) { i.RepliesPending = 0 }, Wake, false},
		{"stop wins", func(i *Input) { i.Control.Stop = true }, None, false},
		{"stop wins while active", func(i *Input) { i.Control.Stop, i.Obs.State = true, Active }, Stop, false},
		{"pause wins", func(i *Input) { i.Control.Paused = true }, None, false},
		{"disabled", func(i *Input) { i.Control.Enabled = false }, None, false},
		{"held for a person", func(i *Input) { i.Control.AwaitingUser = true }, None, false},
		{"completed", func(i *Input) { i.Control.Completed = true }, None, false},
		{"send allowance spent keeps its hold", func(i *Input) { i.SendLimitReached = true }, AwaitUser, false},
		{"deadline", func(i *Input) { i.DeadlineReached = true }, AwaitUser, false},
		{"session lost", func(i *Input) { i.Obs.SessionLost = true }, AwaitUser, false},
		{"target gone", func(i *Input) { i.Obs.Gone = true }, AwaitUser, false},
		{"running turn waits", func(i *Input) { i.Obs.State = Active }, None, false},
		{"pending interaction waits", func(i *Input) { i.Obs.AwaitingInput = true }, None, false},
		{"outside window waits", func(i *Input) { i.InWindow = false }, None, false},
		{"queued messages wait", func(i *Input) { i.Obs.Queued = 1 }, None, false},
		{"background work waits", func(i *Input) { i.Obs.Background = 1 }, None, false},
		{"network down waits", func(i *Input) { i.NetworkDown = true }, None, false},
		{"status unknown waits", func(i *Input) { i.Obs.State = Unknown }, None, false},
		{"usage-limit idle wakes as an idle session would", func(i *Input) { i.Obs.IdleUsageLimit = true }, Wake, true},
		{"observed only never sends", func(i *Input) { i.ObservedOnly = true }, None, false},
		{"observed with wake only is not sent a reply", func(i *Input) { i.ObservedOnly, i.ObservedWake = true, true }, Wake, false},
		{"lanes running keep the reply waiting", func(i *Input) { i.Obs.ActiveChildren = 2 }, None, false},
		{"lanes unverified waits", func(i *Input) { i.Obs.ActiveChildren, i.Obs.ChildrenUnverified = 1, true }, None, false},
		{"a switch back goes first", func(i *Input) { i.SwitchBackReady = true }, SwitchBack, false},
		{"idle spacing does not hold a reply", func(i *Input) {
			i.IdleSpacing = IdleSpacing{First: time.Minute, Max: time.Hour, Unchanged: 3, SinceIdleWake: time.Minute, HoldAfter: 10, Verified: true}
		}, Wake, true},
		{"without a reply idle spacing holds", func(i *Input) {
			i.RepliesPending = 0
			i.IdleSpacing = IdleSpacing{First: time.Minute, Max: time.Hour, Unchanged: 3, SinceIdleWake: time.Minute, HoldAfter: 10, Verified: true}
		}, None, false},
		{"the idle hold still holds", func(i *Input) {
			i.IdleSpacing = IdleSpacing{First: time.Minute, Max: time.Hour, Unchanged: 3, SinceIdleWake: time.Minute, HoldAfter: 3, Verified: true}
		}, AwaitUser, false},
		{"the near-cap reserve still withholds", func(i *Input) { i.SendsNearCap, i.IdleUnchanged = true, true }, None, false},
		{"errored target takes it with the re-prompt", func(i *Input) { i.Obs.State = Error }, Reprompt, false},
	} {
		in := base()
		waiting(&in)
		tc.mut(&in)
		d := Decide(in)
		if d.Action != tc.want || d.ReplyWake != tc.reply {
			t.Errorf("%s: %+v", tc.name, d)
		}
		if tc.reply && d.Reason != ReplyWakeReason {
			t.Errorf("%s: reason %q", tc.name, d.Reason)
		}
	}
}

func TestCarriesReplies(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    Decision
		o    Observation
		want bool
	}{
		{"reply wake", Decision{Action: Wake, Reason: ReplyWakeReason, ReplyWake: true}, Observation{State: Idle}, true},
		{"ordinary idle wake", Decision{Action: Wake, Reason: IdleWakeReason, IdleWake: true}, Observation{State: Idle}, true},
		{"lane settled wake", Decision{Action: Wake, Reason: LaneSettledWakeReason, LaneSettledWake: true}, Observation{State: Idle}, true},
		{"re-prompt after an ordinary error", Decision{Action: Reprompt, Reason: "transient error"}, Observation{State: Error, ErrorClass: ErrUnknown}, true},
		{"re-prompt after a refusal", Decision{Action: Reprompt, Reason: RefusedContinueReason}, Observation{State: Error, ErrorClass: ErrRefused}, false},
		{"re-prompt after a restriction a person resumed", Decision{Action: Reprompt, Reason: DeclineAcknowledgedReason}, Observation{State: Error, ErrorClass: ErrRestricted}, false},
		{"re-prompt into a rate limit", Decision{Action: Reprompt, Reason: "error: rate_limit"}, Observation{State: Error, ErrorClass: ErrRateLimit}, false},
		{"re-prompt into a rate limit with an unknown reset", Decision{Action: Reprompt, Reason: "error: rate_limit"}, Observation{State: Error, ErrorClass: ErrRateLimit, ResetUnknown: true}, false},
		{"re-prompt after an overload", Decision{Action: Reprompt, Reason: "error: overloaded"}, Observation{State: Error, ErrorClass: ErrOverloaded}, true},
		{"refusal reason with no class", Decision{Action: Reprompt, Reason: RefusedContinueReason}, Observation{State: Error}, false},
		{"refused class with another reason", Decision{Action: Reprompt, Reason: "other"}, Observation{State: Error, ErrorClass: ErrRefused}, false},
		{"nudge", Decision{Action: Nudge, Reason: "stalled"}, Observation{State: Active}, false},
		{"none", Decision{Action: None}, Observation{State: Idle}, false},
		{"handoff", Decision{Action: Handoff}, Observation{State: Error}, false},
		{"switch back", Decision{Action: SwitchBack}, Observation{State: Idle}, false},
	} {
		if got := CarriesReplies(tc.d, tc.o); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestRefusalDecisionsNeverCarryAReply(t *testing.T) {
	for _, tc := range []struct {
		name string
		mut  func(*Input)
	}{
		{"refused, spacing passed", func(i *Input) { i.Obs.State, i.Obs.ErrorClass, i.SinceRefusal = Error, ErrRefused, time.Hour }},
		{"refused, still spacing", func(i *Input) { i.Obs.State, i.Obs.ErrorClass, i.RefusalStreak = Error, ErrRefused, 2 }},
		{"restricted", func(i *Input) { i.Obs.State, i.Obs.ErrorClass = Error, ErrRestricted }},
		{"restricted and resumed by a person", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.DeclineAcknowledged = Error, ErrRestricted, true
		}},
	} {
		in := base()
		in.RepliesPending = 1
		tc.mut(&in)
		d := Decide(in)
		if d.ReplyWake || CarriesReplies(d, in.Obs) {
			t.Errorf("%s: %+v carries a reply", tc.name, d)
		}
	}
}

func TestReplyWakeIsNotAnOrdinaryIdleWake(t *testing.T) {
	if OrdinaryIdleWake(Decision{Action: Wake, Reason: ReplyWakeReason, ReplyWake: true}) {
		t.Fatal("a reply wake counted as an ordinary idle wake")
	}
}
