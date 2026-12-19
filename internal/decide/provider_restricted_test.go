package decide

import (
	"testing"
	"time"
)

func TestProviderRestrictedHoldsAndNeverWakesOrMoves(t *testing.T) {
	m := time.Minute
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		action Action
		reason string
		flag   bool
	}{
		{"idle session holds", func(i *Input) { i.Obs.State = Idle }, AwaitUser, ProviderRestrictedReason, true},
		{"active stalled session holds instead of nudging", func(i *Input) {
			i.Obs.State = Active
			i.UnchangedFor, i.StallAfter = 2*time.Hour, 30*m
			i.SinceWake, i.MinWakeInterval = time.Hour, 5*m
		}, AwaitUser, ProviderRestrictedReason, true},
		{"rate limit with available fallback holds instead of handing off", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
			i.Failover = Failover{Eligible: true, Available: true}
		}, AwaitUser, ProviderRestrictedReason, true},
		{"network error holds instead of reprompting", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrNetwork
			i.Reprompts, i.MaxReprompts = 0, 3
		}, AwaitUser, ProviderRestrictedReason, true},
		{"restricted error with decline acknowledgement still holds", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRestricted
			i.DeclineAcknowledged = true
		}, AwaitUser, ProviderRestrictedReason, true},
		{"switch-back ready holds instead of switching back", func(i *Input) {
			i.Obs.State = Idle
			i.SwitchBackReady = true
		}, AwaitUser, ProviderRestrictedReason, true},
		{"pending person reply holds instead of waking", func(i *Input) {
			i.Obs.State = Idle
			i.RepliesPending = 1
		}, AwaitUser, ProviderRestrictedReason, true},
		{"observed wake holds instead of waking", func(i *Input) {
			i.Obs.State = Idle
			i.ObservedOnly, i.ObservedWake = true, true
		}, AwaitUser, ProviderRestrictedReason, true},
		{"network down still holds for local restriction", func(i *Input) {
			i.Obs.State = Idle
			i.NetworkDown = true
		}, AwaitUser, ProviderRestrictedReason, true},
		{"stop wins when idle", func(i *Input) {
			i.Obs.State = Idle
			i.Control.Stop = true
		}, None, "stop requested; session not running", false},
		{"stop wins when active", func(i *Input) {
			i.Obs.State = Active
			i.Control.Stop = true
		}, Stop, "stop requested", false},
		{"pause wins", func(i *Input) {
			i.Obs.State = Idle
			i.Control.Paused = true
		}, None, "paused", false},
		{"disabled wins", func(i *Input) {
			i.Obs.State = Idle
			i.Control.Enabled = false
		}, None, "disabled", false},
		{"awaiting user wins", func(i *Input) {
			i.Obs.State = Idle
			i.Control.AwaitingUser = true
		}, None, "awaiting user", false},
		{"completed wins", func(i *Input) {
			i.Obs.State = Idle
			i.Control.Completed = true
		}, None, "completed", false},
		{"pure observed only stays none", func(i *Input) {
			i.Obs.State = Idle
			i.ObservedOnly = true
		}, None, "between turns" + ObservedReasonSuffix, false},
	} {
		in := base()
		in.ProviderRestricted = true
		tc.mut(&in)
		d := Decide(in)
		if d.Action != tc.action || d.Reason != tc.reason || d.ProviderRestricted != tc.flag {
			t.Errorf("%s: got %s (%q, restricted=%v), want %s (%q, restricted=%v)", tc.name, d.Action, d.Reason, d.ProviderRestricted, tc.action, tc.reason, tc.flag)
		}
		if CarriesReplies(d, in.Obs) {
			t.Errorf("%s: CarriesReplies must be false", tc.name)
		}
	}
}

func TestProviderRestrictionUnreadableFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		action Action
		reason string
	}{
		{"idle fails closed", func(i *Input) { i.Obs.State = Idle }, AwaitUser, ProviderRestrictionUnreadableReason},
		{"error with fallback fails closed", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
			i.Failover = Failover{Eligible: true, Available: true}
		}, AwaitUser, ProviderRestrictionUnreadableReason},
		{"stop wins over unreadable", func(i *Input) { i.Control.Stop = true }, None, "stop requested; session not running"},
		{"pause wins over unreadable", func(i *Input) { i.Control.Paused = true }, None, "paused"},
	} {
		in := base()
		in.ProviderRestrictionUnreadable = true
		tc.mut(&in)
		d := Decide(in)
		if d.Action != tc.action || d.Reason != tc.reason {
			t.Errorf("%s: got %s (%q), want %s (%q)", tc.name, d.Action, d.Reason, tc.action, tc.reason)
		}
	}
}

func TestPersonMoveRefusesRestrictedProvider(t *testing.T) {
	baseMove := func() MoveInput {
		return MoveInput{
			Control:    Control{Enabled: true},
			Route:      "claude-spare",
			From:       "codex-main",
			Current:    "codex-main",
			Configured: true,
			Decided:    None,
		}
	}
	for _, tc := range []struct {
		name string
		mut  func(*MoveInput)
		want MoveVerdict
	}{
		{"unrestricted route allowed", func(*MoveInput) {}, MoveAllowed},
		{"target provider restricted refused", func(m *MoveInput) { m.TargetProviderRestricted = true }, MoveProviderRestricted},
		{"current provider restricted refused", func(m *MoveInput) { m.ProviderRestricted = true }, MoveProviderRestricted},
		{"stop wins over target provider restricted", func(m *MoveInput) { m.Control.Stop = true; m.TargetProviderRestricted = true }, MoveStopped},
		{"pause wins over target provider restricted", func(m *MoveInput) { m.Control.Paused = true; m.TargetProviderRestricted = true }, MoveHeld},
	} {
		mi := baseMove()
		tc.mut(&mi)
		got := PersonMove(mi)
		if got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
		if got == MoveProviderRestricted && got.Reason(mi.Route) == "" {
			t.Errorf("%s: empty reason", tc.name)
		}
	}
}
