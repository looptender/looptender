package accounts

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	evdetail "github.com/looptender/looptender/internal/evidence"
)

const (
	northAccount = "0123456789abcdef0123456789abcdef"
	southAccount = "fedcba9876543210fedcba9876543210"
)

func holdsDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func restrictionOf(t *testing.T, dir, provider string) ProviderRestriction {
	t.Helper()
	f, err := LoadProviderRestrictions(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := ProviderRestrictionFor(f, provider)
	if !ok {
		t.Fatalf("no restriction for %s in %+v", provider, f)
	}
	return r
}

func releasedProviderRestrictionsReader(t *testing.T, dir string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, ProviderRestrictionsFileName))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		SchemaVersion int `json:"schemaVersion"`
		Restrictions  map[string]struct {
			Provider   string           `json:"provider"`
			RecordedAt time.Time        `json:"recordedAt"`
			Loop       string           `json:"loop,omitempty"`
			Evidence   *evdetail.Detail `json:"evidence,omitempty"`
		} `json:"restrictions"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil || f.SchemaVersion != 1 {
		t.Fatalf("v0.6.0 could not read provider-restrictions.json: %v\n%s", err, raw)
	}
	return len(f.Restrictions)
}

func TestProviderRestrictionNamesTheRefusedAccount(t *testing.T) {
	dir := holdsDir(t)
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "claude", RecordedAt: t0, Loop: "orchard-export", Account: northAccount}); err != nil {
		t.Fatal(err)
	}
	if got := restrictionOf(t, dir, "claude-code"); got.Account != northAccount || got.Loop != "orchard-export" {
		t.Fatalf("recorded = %+v", got)
	}
	if n := releasedProviderRestrictionsReader(t, dir); n != 1 {
		t.Fatalf("v0.6.0 reads %d restrictions, want 1", n)
	}

	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "claude-code", RecordedAt: t0.Add(time.Hour), Loop: "orchard-docs", Account: southAccount}); err != nil {
		t.Fatal(err)
	}
	if got := restrictionOf(t, dir, "claude-code"); got.Account != northAccount || got.Loop != "orchard-export" {
		t.Fatalf("the first refusal must keep its account: %+v", got)
	}

	if removed, cleared, err := ClearProviderRestriction(dir, "claude-code"); err != nil || !cleared || removed.Account != northAccount {
		t.Fatalf("clear: %+v %v %v", removed, cleared, err)
	}
	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "claude-code", RecordedAt: t0.Add(2 * time.Hour), Loop: "orchard-docs"}); err != nil {
		t.Fatal(err)
	}
	if got := restrictionOf(t, dir, "claude-code"); got.Account != "" {
		t.Fatalf("a route that states no account must name none: %+v", got)
	}
}

func TestRefusedAccountIsNotCarriedToALaterRestriction(t *testing.T) {
	dir := holdsDir(t)
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "codex", RecordedAt: t0, Account: northAccount}); err != nil {
		t.Fatal(err)
	}
	later := `{"schemaVersion":1,"restrictions":{"codex":{"provider":"codex","recordedAt":"2026-06-02T12:00:00Z","loop":"orchard-docs"}}}`
	if err := os.WriteFile(filepath.Join(dir, ProviderRestrictionsFileName), []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := restrictionOf(t, dir, "codex"); got.Account != "" {
		t.Fatalf("a restriction an earlier release recorded took an older account: %+v", got)
	}
}

func TestUnreadableAccountRecordKeepsTheProviderRestriction(t *testing.T) {
	dir := holdsDir(t)
	if err := os.WriteFile(filepath.Join(dir, AccountHoldsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "codex", RecordedAt: t0, Account: northAccount}); err == nil {
		t.Fatal("the account could not be kept, and nothing said so")
	}
	if got := restrictionOf(t, dir, "codex"); got.Account != "" || !got.RecordedAt.Equal(t0) {
		t.Fatalf("restriction = %+v", got)
	}
}
