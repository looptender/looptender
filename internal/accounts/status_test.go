package accounts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCardStatusSaysOneStateAndOneAction(t *testing.T) {
	present := Evidence{State: "reported_present"}
	review := &QuotaView{Reason: "selection_review_required", unbound: true}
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
		{"signed in elsewhere, needs review here", Card{Provider: "claude-code", Selection: "explicit_directory", Auth: present, Quota: review}, StatusNeedsReview, "review_selection"},
		{"cache unreadable, binding does not hold", Card{Provider: "codex", Auth: present, Quota: unreadable}, StatusNeedsReview, "review_selection"},
		{"antigravity needs review", Card{Provider: "antigravity", Selection: "inherited", Reason: "unsupported", Quota: review}, StatusNeedsReview, "review_selection"},
		{"antigravity matches", Card{Provider: "antigravity", Selection: "inherited", Reason: "unsupported", Quota: matches}, StatusUnsupported, ""},
		{"recorded drift, no quota yet", Card{Provider: "codex", Selection: "inherited", Attention: "context_changed"}, StatusNeedsReview, "review_selection"},
		{"recorded drift, matches here", Card{Provider: "codex", Attention: "context_changed", Reason: "context_changed", Quota: matches}, StatusNotChecked, "check"},
		{"cursor unbound before check", Card{Provider: "cursor", Selection: "externally_managed", unbound: &unboundTrue}, StatusNeedsReview, "review_selection"},
		{"cursor recorded drift, unbound here", Card{Provider: "cursor", Selection: "externally_managed", Attention: "context_changed", Reason: "context_changed", unbound: &unboundTrue}, StatusNeedsReview, "review_selection"},
		{"cursor recorded drift, matches here", Card{Provider: "cursor", Selection: "externally_managed", Attention: "context_changed", Reason: "context_changed", unbound: &unboundFalse}, StatusNotChecked, "check"},
		{"program missing outranks a review", Card{Provider: "claude-code", Selection: "explicit_directory", Auth: present, Quota: review, ProgramMissing: true}, StatusProgramMissing, "update_selection"},
		{"program missing while signed in", Card{Provider: "codex", Auth: present, ProgramMissing: true}, StatusProgramMissing, "update_selection"},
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

func TestProgramPresenceMarksOnlyAMissingProgram(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present")
	if err := os.WriteFile(present, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := File{Entries: []Entry{
		{ID: "a", Provider: "claude-code", CLI: filepath.Join(dir, "versions", "2.1.326")},
		{ID: "b", Provider: "claude-code", CLI: present},
		{ID: "c", Provider: "cursor"},
	}}
	v := View{Cards: []Card{{ID: "a", Provider: "claude-code", Auth: Evidence{State: "reported_present"}}, {ID: "b", Provider: "claude-code"}, {ID: "c", Provider: "cursor"}}}
	AttachProgramPresence(&v, f)
	if !v.Cards[0].ProgramMissing || v.Cards[0].Status.State != StatusProgramMissing || !strings.Contains(v.Cards[0].Status.Text, "removes old versions") {
		t.Fatalf("missing program not said: %+v", v.Cards[0])
	}
	if v.Cards[1].ProgramMissing || v.Cards[2].ProgramMissing {
		t.Fatalf("present or program-less entry marked missing: %+v", v.Cards)
	}
}
