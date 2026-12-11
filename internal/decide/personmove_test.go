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
		Current:    "primary",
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
		{"cap used", with(func(in *MoveInput) { in.NewThread, in.NewThreadGate = true, NewThreadCapped }), MoveNewThreadCap},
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

func TestPersonMoveReasonsNameTheRoute(t *testing.T) {
	for _, v := range []MoveVerdict{MoveAllowed, MoveStopped, MoveHeld, MoveExpired, MoveUnknownRoute, MoveAlreadyThere, MoveNewThreadCap, MoveNewThreadSpacing, MoveNetworkDown, MoveAdmission} {
		if r := v.Reason("example-fallback"); !strings.Contains(r, "example-fallback") {
			t.Errorf("%s: reason %q does not name the route", v, r)
		}
	}
}
