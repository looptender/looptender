package decide

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/evidence"
)

func TestRestrictionScopeByCode(t *testing.T) {
	for _, tc := range []struct {
		code string
		want HoldScope
	}{
		{"billing_error", HoldAccount},
		{" Billing_Error ", HoldAccount},
		{"403", HoldProvider},
		{"restricted", HoldProvider},
		{"permission_denied", HoldProvider},
		{"permission_error", HoldProvider},
		{"forbidden", HoldProvider},
		{"oauth_org_not_allowed", HoldProvider},
		{"account_on_hold", HoldProvider},
		{"", HoldProvider},
		{"billing_error: a private note", HoldProvider},
		{"plan_not_included", HoldProvider},
	} {
		d := evidence.Detail{Source: "claude_result", Code: tc.code}
		if got := RestrictionScope(ErrRestricted, d, true); got != tc.want {
			t.Errorf("%q with a stated account: %q, want %q", tc.code, got, tc.want)
		}
		if got := RestrictionScope(ErrRestricted, d, false); got != HoldProvider {
			t.Errorf("%q with no stated account: %q, want %q", tc.code, got, HoldProvider)
		}
		for _, class := range []ErrorClass{ErrRefused, ErrAuth, ErrRateLimit, ErrOverloaded, ErrNetwork, ErrUnknown, ErrNone, ErrSpend, ""} {
			if got := RestrictionScope(class, d, true); got != HoldNone {
				t.Errorf("%q classed %q: %q, want no hold", tc.code, class, got)
			}
		}
	}
}

func TestRestrictionScopeWithMixedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    evidence.Detail
		want HoldScope
	}{
		{"the documented 402", evidence.Detail{Source: "claude_result", Code: "billing_error", HTTPStatus: evidence.Number(402)}, HoldAccount},
		{"billing in both fields", evidence.Detail{Source: "bb_provider_error", Category: "billing_error", Code: "billing_error"}, HoldAccount},
		{"an unrelated category", evidence.Detail{Source: "codex_events", Category: "invalid_request_error", Code: "billing_error"}, HoldAccount},
		{"a 403 as well", evidence.Detail{Source: "claude_result", Code: "billing_error", HTTPStatus: evidence.Number(403)}, HoldProvider},
		{"an account on hold as well", evidence.Detail{Source: "bb_provider_error", Category: "account_on_hold", Code: "billing_error"}, HoldProvider},
		{"a policy block as well", evidence.Detail{Source: "bb_provider_error", Category: "policy", Code: "billing_error"}, HoldProvider},
		{"billing only as the category", evidence.Detail{Source: "bb_provider_error", Category: "billing_error", Code: "account_suspended"}, HoldProvider},
		{"a person's own definition", evidence.Detail{Source: "custom_result", Code: "billing_error"}, HoldProvider},
		{"a source it does not know", evidence.Detail{Source: "example", Code: "billing_error"}, HoldProvider},
		{"a mapped exit code", evidence.Detail{Source: "process_exit", ExitCode: evidence.Number(3)}, HoldProvider},
		{"no evidence", evidence.Detail{}, HoldProvider},
	} {
		if got := RestrictionScope(ErrRestricted, tc.d, true); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWidestRestrictionCode(t *testing.T) {
	for _, tc := range []struct {
		current string
		others  []string
		want    string
	}{
		{"billing_error", []string{"", "unavailable", "rate_limit", "refusal"}, "billing_error"},
		{"billing_error", []string{"billing_error", "account_on_hold"}, "account_on_hold"},
		{"account_on_hold", []string{"billing_error"}, "account_on_hold"},
		{"rate_limit", []string{"account_on_hold"}, "account_on_hold"},
		{"permission_error", []string{"billing_error", "account_on_hold"}, "account_on_hold"},
		{"permission_error", []string{"billing_error", "forbidden"}, "permission_error"},
	} {
		if got := WidestRestrictionCode(tc.current, tc.others...); got != tc.want {
			t.Errorf("%q with %q: %q, want %q", tc.current, tc.others, got, tc.want)
		}
	}
}

func TestAccountHoldNeverWakesRepromptsOrMoves(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		action Action
		reason string
	}{
		{"idle", func(i *Input) { i.Obs.State = Idle }, AwaitUser, AccountHeldReason},
		{"stalled turn", func(i *Input) {
			i.Obs.State, i.UnchangedFor, i.StallAfter = Active, 2*time.Hour, 30*time.Minute
		}, AwaitUser, AccountHeldReason},
		{"limit with a healthy fallback", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
			i.Failover = Failover{Eligible: true, Available: true}
		}, AwaitUser, AccountHeldReason},
		{"network error", func(i *Input) { i.Obs.State, i.Obs.ErrorClass, i.MaxReprompts = Error, ErrNetwork, 3 }, AwaitUser, AccountHeldReason},
		{"acknowledged restriction", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.DeclineAcknowledged = Error, ErrRestricted, true
		}, AwaitUser, AccountHeldReason},
		{"switch-back ready", func(i *Input) { i.Obs.State, i.SwitchBackReady = Idle, true }, AwaitUser, AccountHeldReason},
		{"a reply waits", func(i *Input) { i.Obs.State, i.RepliesPending = Idle, 1 }, AwaitUser, AccountHeldReason},
		{"the whole provider is restricted too", func(i *Input) { i.Obs.State, i.ProviderRestricted = Idle, true }, AwaitUser, ProviderRestrictedReason},
		{"stop wins on an idle session", func(i *Input) { i.Obs.State, i.Control.Stop = Idle, true }, None, "stop requested; session not running"},
		{"stop wins on a running session", func(i *Input) { i.Obs.State, i.Control.Stop = Active, true }, Stop, "stop requested"},
		{"pause wins", func(i *Input) { i.Obs.State, i.Control.Paused = Idle, true }, None, "paused"},
	} {
		for _, unreadable := range []bool{false, true} {
			in := base()
			in.AccountHeld, in.AccountHoldsUnreadable = !unreadable, unreadable
			tc.mut(&in)
			want := tc.reason
			if unreadable && want == AccountHeldReason {
				want = AccountHoldsUnreadableReason
			}
			d := Decide(in)
			if d.Action != tc.action || d.Reason != want {
				t.Errorf("%s (unreadable %v): %s (%q), want %s (%q)", tc.name, unreadable, d.Action, d.Reason, tc.action, want)
			}
			if CarriesReplies(d, in.Obs) {
				t.Errorf("%s: a held loop must not carry replies", tc.name)
			}
		}
	}
}

func TestPersonMoveRefusesAHeldAccount(t *testing.T) {
	for _, tc := range []struct {
		name string
		mut  func(*MoveInput)
		want MoveVerdict
	}{
		{"neither account held", func(*MoveInput) {}, MoveAllowed},
		{"the target's account held", func(m *MoveInput) { m.TargetAccountHeld = true }, MoveAccountHeld},
		{"the current account held", func(m *MoveInput) { m.AccountHeld = true }, MoveAccountHeld},
		{"stop wins", func(m *MoveInput) { m.TargetAccountHeld, m.Control.Stop = true, true }, MoveStopped},
		{"pause wins", func(m *MoveInput) { m.TargetAccountHeld, m.Control.Paused = true, true }, MoveHeld},
	} {
		in := MoveInput{Control: Control{Enabled: true}, Route: "south", From: "north", Current: "north", Configured: true, Decided: None}
		tc.mut(&in)
		got := PersonMove(in)
		if got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
		if got == MoveAccountHeld && got.Reason("south") == MoveVerdict("").Reason("south") {
			t.Errorf("%s: no reason of its own", tc.name)
		}
	}
}

func TestNarrowRestriction(t *testing.T) {
	forbidden := evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(403)}
	coded := func(category, code string) evidence.Detail {
		return evidence.Detail{Source: "bb_provider_error", Category: category, Code: code}
	}
	for _, tc := range []struct {
		name            string
		d               evidence.Detail
		stated, several bool
		want            NarrowVerdict
	}{
		{"a bare 403", forbidden, true, false, NarrowAllowed},
		{"permission_error", coded("", "permission_error"), true, false, NarrowAllowed},
		{"permission_denied", coded("", "permission_denied"), true, false, NarrowAllowed},
		{"forbidden", coded("", "forbidden"), true, false, NarrowAllowed},
		{"oauth_org_not_allowed", coded("", "oauth_org_not_allowed"), true, false, NarrowAllowed},
		{"billing beside a 403", evidence.Detail{Source: "claude_result", Code: "billing_error", HTTPStatus: evidence.Number(403)}, true, false, NarrowAllowed},
		{"no evidence", evidence.Detail{}, true, false, NarrowAllowed},
		{"no stated account", forbidden, false, false, NarrowNoAccount},
		{"a second account refused", forbidden, true, true, NarrowSeveralAccounts},
		{"account on hold", coded("", "account_on_hold"), true, false, NarrowRealRestriction},
		{"account on hold as the category", coded("account_on_hold", "permission_error"), true, false, NarrowRealRestriction},
		{"a policy block as the category", coded("policy", "permission_error"), true, false, NarrowRealRestriction},
		{"a policy code", coded("", "cyberPolicy"), true, false, NarrowRealRestriction},
		{"on hold wins over the other reasons", coded("", "account_on_hold"), false, true, NarrowRealRestriction},
	} {
		if got := NarrowRestriction(tc.d, tc.stated, tc.several); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWiderRestriction(t *testing.T) {
	d := func(code string) evidence.Detail { return evidence.Detail{Source: "codex_events", Code: code} }
	order := []evidence.Detail{d("billing_error"), d("permission_error"), d("account_on_hold")}
	for i, current := range order {
		for j, next := range order {
			if got := WiderRestriction(current, next); got != (j > i) {
				t.Errorf("%s then %s: %v", current.Code, next.Code, got)
			}
		}
	}
}
