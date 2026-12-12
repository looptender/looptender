package decide

import (
	"strings"
	"testing"
	"time"
)

func TestPersonMove(t *testing.T) {
	ready := MoveInput{
		Control:    Control{Enabled: true},
		RequestAge: time.Minute,
		Route:      "example-fallback",
		From:       "primary",
		Current:    "primary",
		Decided:    None,
		Configured: true,
		Obs:        Observation{State: Idle},
	}
	with := func(f func(*MoveInput)) MoveInput {
		in := ready
		f(&in)
		return in
	}
	cases := []struct {
		name string
		in   MoveInput
		want MoveVerdict
	}{
		{"allowed", ready, MoveAllowed},
		{"allowed over a wake", with(func(in *MoveInput) { in.Decided = Wake }), MoveAllowed},
		{"allowed over a nudge", with(func(in *MoveInput) { in.Decided = Nudge }), MoveAllowed},
		{"a hold this check decides wins", with(func(in *MoveInput) { in.Decided = AwaitUser }), MoveCheckHeld},
		{"an auth hold wins", with(func(in *MoveInput) { in.Decided, in.Obs = AwaitUser, Observation{State: Error, ErrorClass: ErrAuth} }), MoveCheckHeld},
		{"target gone wins", with(func(in *MoveInput) { in.Decided, in.Obs = AwaitUser, Observation{State: Idle, Gone: true} }), MoveCheckHeld},
		{"an unknown error never moves", with(func(in *MoveInput) { in.Decided, in.Obs = AwaitUser, Observation{State: Error, ErrorClass: ErrUnknown} }), MoveCheckHeld},
		{"an unknown error being re-prompted never moves", with(func(in *MoveInput) { in.Decided, in.Obs = Reprompt, Observation{State: Error, ErrorClass: ErrUnknown} }), MoveCheckHeld},
		{"a limit handoff of the check's own wins", with(func(in *MoveInput) { in.Decided = Handoff }), MoveCheckHeld},
		{"switch-back of the check's own wins", with(func(in *MoveInput) { in.Decided = SwitchBack }), MoveCheckHeld},
		{"no decision is not a wait", with(func(in *MoveInput) { in.Decided = "" }), MoveCheckHeld},
		{"skip handoff once wins", with(func(in *MoveInput) { in.SkipHandoffOnce = true }), MoveSkipOnce},
		{"the loop left the reviewed route", with(func(in *MoveInput) { in.Current = "example-other" }), MoveMovedAway},
		{"a request with no from", with(func(in *MoveInput) { in.From = "" }), MoveMovedAway},
		{"allowed while active", with(func(in *MoveInput) { in.Obs.State = Active }), MoveAllowed},
		{"allowed at a rate limit", with(func(in *MoveInput) { in.Obs = Observation{State: Error, ErrorClass: ErrRateLimit} }), MoveAllowed},
		{"opted in and within limits", with(func(in *MoveInput) { in.NewThread, in.NewThreadGate = true, NewThreadAllowed }), MoveAllowed},
		{"stop wins", with(func(in *MoveInput) { in.Control.Stop, in.Control.Paused = true, true }), MoveStopped},
		{"stop wins over a stale request", with(func(in *MoveInput) { in.Control.Stop, in.RequestAge = true, time.Hour }), MoveStopped},
		{"pause wins", with(func(in *MoveInput) { in.Control.Paused = true }), MoveHeld},
		{"disabled", with(func(in *MoveInput) { in.Control.Enabled = false }), MoveHeld},
		{"holding for a person", with(func(in *MoveInput) { in.Control.AwaitingUser = true }), MoveHeld},
		{"completed", with(func(in *MoveInput) { in.Control.Completed = true }), MoveHeld},
		{"pause wins over a declined route", with(func(in *MoveInput) {
			in.Control.Paused = true
			in.Obs = Observation{State: Error, ErrorClass: ErrRefused}
		}), MoveHeld},
		{"expired", with(func(in *MoveInput) { in.RequestAge = PersonMoveTTL + time.Second }), MoveExpired},
		{"at the expiry", with(func(in *MoveInput) { in.RequestAge = PersonMoveTTL }), MoveAllowed},
		{"from the future", with(func(in *MoveInput) { in.RequestAge = -time.Second }), MoveExpired},
		{"observed-only route", with(func(in *MoveInput) { in.ObservedOnly = true }), MoveObservedOnly},
		{"observed-only route with no routes configured", with(func(in *MoveInput) { in.ObservedOnly, in.Configured = true, false }), MoveObservedOnly},
		{"pause wins over an observed-only route", with(func(in *MoveInput) { in.ObservedOnly, in.Control.Paused = true, true }), MoveHeld},
		{"stop wins over an observed-only route", with(func(in *MoveInput) { in.ObservedOnly, in.Control.Stop = true, true }), MoveStopped},
		{"an expired request on an observed-only route", with(func(in *MoveInput) { in.ObservedOnly, in.RequestAge = true, PersonMoveTTL+time.Second }), MoveExpired},
		{"not configured", with(func(in *MoveInput) { in.Configured = false }), MoveUnknownRoute},
		{"disabled route", with(func(in *MoveInput) { in.Disabled = true }), MoveUnknownRoute},
		{"no route", with(func(in *MoveInput) { in.Route = "" }), MoveUnknownRoute},
		{"already there", with(func(in *MoveInput) { in.Current = "example-fallback" }), MoveAlreadyThere},
		{"refused", with(func(in *MoveInput) { in.Obs = Observation{State: Error, ErrorClass: ErrRefused} }), MoveDeclined},
		{"restricted", with(func(in *MoveInput) { in.Obs = Observation{State: Error, ErrorClass: ErrRestricted} }), MoveDeclined},
		{"refusal streak counting", with(func(in *MoveInput) { in.RefusalStreak = 1 }), MoveDeclined},
		{"held on a declined target", with(func(in *MoveInput) { in.DeclineHeld = true }), MoveDeclined},
		{"declined wins over an opted-in candidate", with(func(in *MoveInput) {
			in.Obs = Observation{State: Error, ErrorClass: ErrRestricted}
			in.NewThread, in.NewThreadGate = true, NewThreadAllowed
		}), MoveDeclined},
		{"unknown creation on record", with(func(in *MoveInput) { in.NewThreadPending = true }), MoveNewThreadPending},
		{"person cap used", with(func(in *MoveInput) { in.NewThread, in.NewThreadGate = true, NewThreadCapped }), MoveNewThreadCap},
		{"person count unreadable", with(func(in *MoveInput) { in.NewThread, in.NewThreadGate = true, NewThreadPersonCountUnknown }), MovePersonCountBad},
		{"an unreadable count does not stop a move that starts no thread", with(func(in *MoveInput) { in.NewThreadGate = NewThreadPersonCountUnknown }), MoveAllowed},
		{"a request Studio did not issue", with(func(in *MoveInput) { in.NotIssued = true }), MoveNotIssued},
		{"a request Studio did not issue, even within its limits", with(func(in *MoveInput) {
			in.NotIssued, in.NewThread, in.NewThreadGate = true, true, NewThreadAllowed
		}), MoveNotIssued},
		{"stop wins over a request Studio did not issue", with(func(in *MoveInput) { in.NotIssued, in.Control.Stop = true, true }), MoveStopped},
		{"pause wins over a request Studio did not issue", with(func(in *MoveInput) { in.NotIssued, in.Control.Paused = true, true }), MoveHeld},
		{"an issued request past the expiry Studio set", with(func(in *MoveInput) { in.GrantExpired = true }), MoveExpired},
		{"too soon", with(func(in *MoveInput) { in.NewThread, in.NewThreadGate = true, NewThreadTooSoon }), MoveNewThreadSpacing},
		{"cap is ignored without the opt-in", with(func(in *MoveInput) { in.NewThreadGate = NewThreadCapped }), MoveAllowed},
		{"network down", with(func(in *MoveInput) { in.NetworkDown = true }), MoveNetworkDown},
		{"admission deferred", with(func(in *MoveInput) { in.AdmissionDefer = true }), MoveAdmission},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PersonMove(c.in); got != c.want {
				t.Fatalf("PersonMove = %s, want %s", got, c.want)
			}
		})
	}
}

func TestPersonMoveObservedOnlyReasonIsPlain(t *testing.T) {
	if r := MoveObservedOnly.Reason("example-fallback"); r != "this loop's route is observed only; looptender does not send on it, so a move is not offered yet" {
		t.Errorf("reason = %q", r)
	}
}

func TestPersonMoveReasonsNameTheRoute(t *testing.T) {
	for _, v := range []MoveVerdict{MoveAllowed, MoveStopped, MoveHeld, MoveExpired, MoveUnknownRoute, MoveAlreadyThere, MoveNewThreadCap, MoveNewThreadSpacing, MoveNetworkDown, MoveAdmission} {
		if r := v.Reason("example-fallback"); !strings.Contains(r, "example-fallback") {
			t.Errorf("%s: reason %q does not name the route", v, r)
		}
	}
}

func TestPersonNewThreadGateKeepsItsOwnCapAndSpacing(t *testing.T) {
	hour := time.Hour
	cases := []struct {
		name      string
		sinceLast time.Duration
		any       bool
		used, max int
		known     bool
		want      NewThreadVerdict
	}{
		{"none started yet", 0, false, 0, 3, true, NewThreadAllowed},
		{"an hour after the last", hour, true, 1, 3, true, NewThreadAllowed},
		{"well after the last", 3 * hour, true, 2, 3, true, NewThreadAllowed},
		{"inside the hour", hour - time.Second, true, 1, 3, true, NewThreadTooSoon},
		{"just started one", 0, true, 1, 3, true, NewThreadTooSoon},
		{"own cap used", 3 * hour, true, 3, 3, true, NewThreadCapped},
		{"over its own cap", 3 * hour, true, 7, 3, true, NewThreadCapped},
		{"own cap used wins over spacing", 0, true, 3, 3, true, NewThreadCapped},
		{"count unreadable fails closed", 3 * hour, true, 0, 3, false, NewThreadPersonCountUnknown},
		{"count unreadable with none started", 0, false, 0, 3, false, NewThreadPersonCountUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PersonNewThreadGate(c.sinceLast, hour, c.any, c.used, c.max, c.known); got != c.want {
				t.Fatalf("PersonNewThreadGate = %s, want %s", got, c.want)
			}
		})
	}
	if got := NewThreadGate(3, 3, 3*hour, hour, true); got != NewThreadCapped {
		t.Fatalf("the automatic gate at its cap = %s, want %s", got, NewThreadCapped)
	}
	if got := PersonMove(MoveInput{Control: Control{Enabled: true}, RequestAge: time.Minute, Route: "example-codex", From: "primary", Current: "primary", Decided: None, Configured: true, Obs: Observation{State: Idle}, NewThread: true, NewThreadGate: PersonNewThreadGate(3*hour, hour, true, 0, 3, true)}); got != MoveAllowed {
		t.Fatalf("a person's move at the automatic cap = %s, want %s", got, MoveAllowed)
	}
}
