package accounts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	evdetail "github.com/looptender/looptender/internal/evidence"
)

func TestCanonicalProvider(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"claude", "claude-code"},
		{"CLAUDE-CODE", "claude-code"},
		{"claude_code", "claude-code"},
		{"anthropic", "claude-code"},
		{"codex", "codex"},
		{"OpenAI", "codex"},
		{"antigravity", "antigravity"},
		{"agy", "antigravity"},
		{"cursor", "cursor"},
		{"grok", "cursor"},
		{"example-provider", "example-provider"},
		{"", ""},
		{"   ", ""},
		{"bad provider name", ""},
		{"../escape", ""},
	} {
		if got := CanonicalProvider(tc.in); got != tc.want {
			t.Errorf("CanonicalProvider(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProviderRestrictionsRoundTripAndPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := LoadProviderRestrictions(dir)
	if err != nil || len(f.Restrictions) != 0 {
		t.Fatalf("empty load: %+v %v", f, err)
	}
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ev := evdetail.Detail{
		Source:     "claude_result",
		Category:   "restricted",
		Code:       "account_on_hold",
		HTTPStatus: evdetail.Number(403),
	}
	if err := RecordProviderRestriction(dir, ProviderRestriction{
		Provider:   "claude",
		RecordedAt: t0,
		Loop:       "example-loop",
		Evidence:   &ev,
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	p := filepath.Join(dir, ProviderRestrictionsFileName)
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", st.Mode().Perm())
	}
	f, err = LoadProviderRestrictions(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	got, ok := ProviderRestrictionFor(f, "claude-code")
	if !ok || got.Provider != "claude-code" || !got.RecordedAt.Equal(t0) || got.Loop != "example-loop" || got.Evidence == nil || got.Evidence.Code != "account_on_hold" {
		t.Fatalf("loaded = %+v ok=%v", got, ok)
	}
	if _, ok := ProviderRestrictionFor(f, "codex"); ok {
		t.Fatal("codex should not be restricted")
	}
	if err := RecordProviderRestriction(dir, ProviderRestriction{
		Provider:   "claude-code",
		RecordedAt: t0.Add(time.Hour),
		Loop:       "second-loop",
	}); err != nil {
		t.Fatalf("second record: %v", err)
	}
	f, err = LoadProviderRestrictions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := ProviderRestrictionFor(f, "claude"); !got.RecordedAt.Equal(t0) || got.Loop != "example-loop" {
		t.Fatalf("first-seen metadata should be preserved: %+v", got)
	}
	removed, cleared, err := ClearProviderRestriction(dir, "claude")
	if err != nil || !cleared || removed.Provider != "claude-code" {
		t.Fatalf("clear: %+v cleared=%v err=%v", removed, cleared, err)
	}
	if _, cleared, err := ClearProviderRestriction(dir, "claude-code"); err != nil || cleared {
		t.Fatalf("second clear: cleared=%v err=%v", cleared, err)
	}
	f, err = LoadProviderRestrictions(dir)
	if err != nil || len(f.Restrictions) != 0 {
		t.Fatalf("after clear: %+v %v", f, err)
	}
}

func TestProviderRestrictionsSanitizesEvidenceAndRejectsCorruptStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ev := evdetail.Detail{
		Source:   "claude_result",
		Category: "secret-prompt-text-never-stored",
		Code:     "Bearer sk-example-secret",
	}
	if err := RecordProviderRestriction(dir, ProviderRestriction{
		Provider:   "claude-code",
		RecordedAt: t0,
		Loop:       "bad\x00loop",
		Evidence:   &ev,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ProviderRestrictionsFileName))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if strings.Contains(s, "secret-prompt-text") || strings.Contains(s, "sk-example-secret") || strings.Contains(s, "bad") {
		t.Fatalf("unsanitized content persisted: %s", s)
	}

	if err := os.WriteFile(filepath.Join(dir, ProviderRestrictionsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProviderRestrictions(dir); err == nil {
		t.Fatal("expected error loading corrupt store")
	}
	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "codex", RecordedAt: t0}); err == nil {
		t.Fatal("expected error recording into corrupt store")
	}
	if _, _, err := ClearProviderRestriction(dir, "claude-code"); err == nil {
		t.Fatal("expected error clearing corrupt store")
	}
}
