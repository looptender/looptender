package decide

import (
	"testing"
	"time"
)

func TestNetworkDownWaitsInsteadOfSpendingRecovery(t *testing.T) {
	m := time.Minute
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		action Action
		reason string
	}{
		{"unknown error", func(*Input) {}, None, NetworkDownReason},
		{"network error with a fallback", func(i *Input) {
			i.Obs.ErrorClass, i.Failover = ErrNetwork, Failover{Eligible: true, Available: true}
		}, None, NetworkDownReason},
		{"rate limit with a fallback", func(i *Input) {
			i.Obs.ErrorClass, i.Failover = ErrRateLimit, Failover{Eligible: true, Available: true}
		}, None, NetworkDownReason},
		{"auth error is not held while offline", func(i *Input) { i.Obs.ErrorClass = ErrAuth }, None, NetworkDownReason},
		{"re-prompt cap reached is not held while offline", func(i *Input) { i.Reprompts, i.SinceLastReprompt = 3, 60*m }, None, NetworkDownReason},
		{"backing off", func(i *Input) { i.Reprompts, i.SinceLastReprompt = 1, m }, None, NetworkDownReason},
		{"queued message", func(i *Input) { i.Obs.Queued = 1 }, None, "messages already queued after error"},
		{"provider retrying", func(i *Input) { i.Obs.Retrying = true }, None, "provider is retrying the turn"},
		{"stop", func(i *Input) { i.Control.Stop = true }, None, "stop requested; session not running"},
		{"pause", func(i *Input) { i.Control.Paused = true }, None, "paused"},
		{"awaiting user", func(i *Input) { i.Control.AwaitingUser = true }, None, "awaiting user"},
		{"deadline", func(i *Input) { i.DeadlineReached = true }, AwaitUser, ""},
		{"send limit", func(i *Input) { i.SendLimitReached = true }, AwaitUser, ""},
		{"child waiting on a person", func(i *Input) { i.Obs.AwaitingChildren = []string{"thr_example_a"} }, AwaitUser, ""},
		{"pending interaction", func(i *Input) { i.Obs.AwaitingInput = true }, None, "waiting on a person (pending interaction)"},
		{"active child", func(i *Input) { i.Obs.ActiveChildren = 1 }, None, NetworkDownReason},
		{"child status unverified", func(i *Input) { i.Obs.ChildrenUnverified = true }, None, NetworkDownReason},
		{"idle session, active child", func(i *Input) { i.Obs.State, i.Obs.ActiveChildren = Idle, 1 }, None, "child work running"},
		{"outside window", func(i *Input) { i.InWindow = false }, None, "outside window"},
		{"idle session is not woken", func(i *Input) { i.Obs.State = Idle }, None, NetworkDownReason},
		{"idle session, queued message", func(i *Input) { i.Obs.State, i.Obs.Queued = Idle, 1 }, None, "messages already queued"},
		{"idle session with a person's reply", func(i *Input) { i.Obs.State, i.RepliesPending = Idle, 1 }, None, NetworkDownReason},
		{"idle session, lane finished", func(i *Input) { i.Obs.State, i.UnannouncedLanes, i.MaxLaneNotices = Idle, 1, 3 }, None, NetworkDownReason},
		{"idle session, lane finished while another works", func(i *Input) {
			i.Obs.State, i.Obs.ActiveChildren, i.UnannouncedLanes, i.MaxLaneNotices = Idle, 1, 1, 3
		}, None, NetworkDownReason},
		{"idle session, lane in error while another works", func(i *Input) {
			i.Obs.State, i.Obs.ActiveChildren, i.Obs.ErroredChildren = Idle, 1, []string{"thr_example_a"}
			i.UnannouncedErroredChildren, i.MaxChildErrorNotices = 1, 3
		}, None, NetworkDownReason},
		{"idle session, usage running out while a lane works", func(i *Input) { i.Obs.State, i.Obs.ActiveChildren, i.UsageWarning = Idle, 1, true }, None, NetworkDownReason},
		{"idle session, host overloaded while a lane works", func(i *Input) { i.Obs.State, i.Obs.ActiveChildren, i.HostOverload = Idle, 1, true }, None, NetworkDownReason},
		{"idle session, assignment ready while a lane works", func(i *Input) { i.Obs.State, i.Obs.ActiveChildren, i.AssignmentReady = Idle, 1, 1 }, None, NetworkDownReason},
		{"idle session, stop", func(i *Input) { i.Obs.State, i.Control.Stop = Idle, true }, None, "stop requested; session not running"},
		{"idle session, paused", func(i *Input) { i.Obs.State, i.Control.Paused = Idle, true }, None, "paused"},
		{"idle session, awaiting user", func(i *Input) { i.Obs.State, i.Control.AwaitingUser = Idle, true }, None, "awaiting user"},
		{"switch-back waits", func(i *Input) { i.Obs.State, i.SwitchBackReady = Idle, true }, None, NetworkDownReason},
		{"active session that has not stalled", func(i *Input) { i.Obs.State = Active }, None, "active"},
		{"stalled session is not nudged", func(i *Input) { i.Obs.State, i.UnchangedFor, i.MaxNudges = Active, 2*time.Hour, 3 }, None, NetworkDownReason},
		{"stalled session with nudges spent is not held", func(i *Input) { i.Obs.State, i.UnchangedFor, i.MaxNudges, i.Nudges = Active, 2*time.Hour, 3, 3 }, None, NetworkDownReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			in.Obs = Observation{State: Error, ErrorClass: ErrUnknown}
			in.NetworkDown = true
			tc.mut(&in)
			d := Decide(in)
			if d.Action != tc.action || tc.reason != "" && d.Reason != tc.reason {
				t.Fatalf("%+v", d)
			}
			if d.Action == Reprompt || d.Action == Handoff || d.Action == Wake || d.Action == Nudge || d.Action == SwitchBack {
				t.Fatalf("recovery spent into a dead network: %+v", d)
			}
		})
	}
	in := base()
	in.Obs = Observation{State: Error, ErrorClass: ErrUnknown}
	if d := Decide(in); d.Action != Reprompt {
		t.Fatalf("%+v", d)
	}
}
