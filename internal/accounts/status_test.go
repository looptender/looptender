package accounts

import (
	"strings"
	"testing"
)

func TestCardStatusSaysOneStateAndOneAction(t *testing.T) {
	present := Evidence{State: "reported_present"}
	review := &QuotaView{Reason: "selection_review_required", unbound: true}
	// The cache could not be read, but the binding still does not hold.
	unreadable := &QuotaView{Reason: "cache_unavailable", unbound: true}
	matches := &QuotaView{Reason: "not_checked"}
	unboundTrue, unboundFalse := true, false
	for _, tc := range []struct {
		name   string
		card   Card
		state  string
		action string
	}{
		{"never checked", Card{Provider: "codex", Auth: Evidence{State: "unchecked"}}, StatusNotChecked, "check"},
		{"signed in", Card{Provider: "codex", Auth: present}, StatusSignedIn, ""},
		{"signed in, old check", Card{Provider: "codex", Auth: Evidence{State: "reported_present", CheckAgain: true}}, StatusSignedIn, "check"},
		{"not signed in", Card{Provider: "claude-code", Auth: Evidence{State: "reported_absent"}}, StatusNotSignedIn, "sign_in"},
		{"check failed", Card{Provider: "codex", Auth: Evidence{State: "unavailable"}, Attention: "check_failed", Reason: "timeout"}, StatusCheckFailed, "check"},
		{"unsupported", Card{Provider: "antigravity", Reason: "unsupported"}, StatusUnsupported, ""},
		// This reader's environment does not match the binding, although the
		// last check (from the session that added it) reported a login.
		{"signed in elsewhere, needs review here", Card{Provider: "claude-code", Selection: "explicit_directory", Auth: present, Quota: review}, StatusNeedsReview, "review_selection"},
		{"cache unreadable, binding does not hold", Card{Provider: "codex", Auth: present, Quota: unreadable}, StatusNeedsReview, "review_selection"},
		// Antigravity sign-in is not checked, but its binding and quota are.
		{"antigravity needs review", Card{Provider: "antigravity", Selection: "inherited", Reason: "unsupported", Quota: review}, StatusNeedsReview, "review_selection"},
		{"antigravity matches", Card{Provider: "antigravity", Selection: "inherited", Reason: "unsupported", Quota: matches}, StatusUnsupported, ""},
		{"recorded drift, no quota yet", Card{Provider: "codex", Selection: "inherited", Attention: "context_changed"}, StatusNeedsReview, "review_selection"},
		// Another environment's check recorded drift; this reader matches.
		{"recorded drift, matches here", Card{Provider: "codex", Attention: "context_changed", Reason: "context_changed", Quota: matches}, StatusNotChecked, "check"},
		// Cursor sign-in is checked externally without quota; unbound triggers review, matching check offers check.
		{"cursor unbound before check", Card{Provider: "cursor", Selection: "externally_managed", unbound: &unboundTrue}, StatusNeedsReview, "review_selection"},
		{"cursor recorded drift, unbound here", Card{Provider: "cursor", Selection: "externally_managed", Attention: "context_changed", Reason: "context_changed", unbound: &unboundTrue}, StatusNeedsReview, "review_selection"},
		{"cursor recorded drift, matches here", Card{Provider: "cursor", Selection: "externally_managed", Attention: "context_changed", Reason: "context_changed", unbound: &unboundFalse}, StatusNotChecked, "check"},
		{"cursor legacy unsupported, matches here", Card{Provider: "cursor", Selection: "externally_managed", Reason: "unsupported", unbound: &unboundFalse}, StatusNotChecked, "check"},
	} {
		s := cardStatus(tc.card)
		if s.State != tc.state || s.Action != tc.action || s.Text == "" || (s.Action != "") != (s.ActionText != "") {
			t.Errorf("%s: %+v, want %s/%s", tc.name, s, tc.state, tc.action)
		}
		if strings.Contains(strings.ToLower(s.Text+s.ActionText), "quota") {
			t.Errorf("%s: the state line implies a quota: %+v", tc.name, s)
		}
	}
	inherited := cardStatus(Card{Provider: "codex", Selection: "inherited", Quota: review})
	explicit := cardStatus(Card{Provider: "codex", Selection: "explicit_directory", Quota: review})
	agy := cardStatus(Card{Provider: "antigravity", Selection: "inherited", Reason: "unsupported", Quota: review})
	if !strings.Contains(inherited.ActionText, "explicitly") || strings.Contains(explicit.ActionText, "explicitly") || strings.Contains(agy.ActionText, "explicitly") {
		t.Error("only a provider with an explicit mode is told to select its directory explicitly", inherited, explicit, agy)
	}
	for _, s := range []Status{inherited, explicit, agy} {
		if strings.Contains(s.ActionText, "any terminal") || strings.Contains(s.ActionText, "everywhere") {
			t.Error("review action overclaims where the binding holds", s)
		}
	}
}
