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
		{"lanes running still gets the reply", func(i *Input) { i.Obs.ActiveChildren = 2 }, Wake, true},
		{"lanes unverified waits", func(i *Input) { i.Obs.ActiveChildren, i.Obs.ChildrenUnverified = 1, true }, None, false},
		{"before a switch back", func(i *Input) { i.SwitchBackReady = true }, Wake, true},
		{"idle spacing does not hold a reply", func(i *Input) {
			i.IdleSpacing = IdleSpacing{Max: time.Hour, Unchanged: 3, SinceIdleWake: time.Minute, HoldAfter: 3, Verified: true}
		}, Wake, true},
		{"near the send cap a reply still goes", func(i *Input) { i.SendsNearCap, i.IdleUnchanged = true, true }, Wake, true},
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

func TestReplyWakeIsNotAnOrdinaryIdleWake(t *testing.T) {
	if OrdinaryIdleWake(Decision{Action: Wake, Reason: ReplyWakeReason, ReplyWake: true}) {
		t.Fatal("a reply wake counted as an ordinary idle wake")
	}
}
