package accounts

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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

func TestAccountHoldRoundTrip(t *testing.T) {
	dir := holdsDir(t)
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ev := evdetail.Detail{Source: "claude_result", Category: "a private note", Code: "billing_error", HTTPStatus: evdetail.Number(402)}
	hold := AccountHold{Account: northAccount, Provider: "claude", RecordedAt: t0, Loop: "orchard-export", Evidence: &ev, SetBy: HoldSetBySignal}
	if err := RecordAccountHold(dir, hold); err != nil {
		t.Fatal(err)
	}
	again := hold
	again.RecordedAt, again.Loop = t0.Add(time.Hour), "orchard-docs"
	if err := RecordAccountHold(dir, again); err != nil {
		t.Fatal(err)
	}
	f, err := LoadAccountHolds(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := f.Holds[northAccount]
	if len(f.Holds) != 1 || got.Provider != "claude-code" || !got.RecordedAt.Equal(t0) || got.Loop != "orchard-export" || got.SetBy != HoldSetBySignal || got.Evidence == nil || got.Evidence.Code != "billing_error" || got.Evidence.Category != "unavailable" {
		t.Fatalf("holds = %+v", f.Holds)
	}
	st, err := os.Stat(filepath.Join(dir, AccountHoldsFileName))
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("file mode: %v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ProviderRestrictionsFileName)); !os.IsNotExist(err) {
		t.Fatalf("an account hold wrote provider-restrictions.json: %v", err)
	}

	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "codex", RecordedAt: t0, Account: southAccount}); err != nil {
		t.Fatal(err)
	}
	if _, cleared, err := ClearProviderRestriction(dir, "codex"); err != nil || !cleared {
		t.Fatalf("clear restriction: %v %v", cleared, err)
	}
	if f, err := LoadAccountHolds(dir); err != nil || len(f.Holds) != 1 || len(f.RestrictedAccounts) != 0 {
		t.Fatalf("clearing a provider restriction must keep account holds: %+v %v", f, err)
	}
	if _, cleared, err := ClearAccountHold(dir, southAccount); err != nil || cleared {
		t.Fatalf("clearing an account that is not held: %v %v", cleared, err)
	}
	if removed, cleared, err := ClearAccountHold(dir, northAccount); err != nil || !cleared || removed.Loop != "orchard-export" {
		t.Fatalf("clear: %+v %v %v", removed, cleared, err)
	}
	if f, err := LoadAccountHolds(dir); err != nil || len(f.Holds) != 0 {
		t.Fatalf("after clear: %+v %v", f, err)
	}
}

func TestUnreadableAccountHoldsAreNeverOverwritten(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	hold := func(fields string) string {
		return `{"schemaVersion":1,"holds":{"` + northAccount + `":{` + fields + `}}}`
	}
	for name, raw := range map[string]string{
		"not JSON":        "{corrupt",
		"a later schema":  `{"schemaVersion":2}`,
		"unknown field":   `{"schemaVersion":1,"other":1}`,
		"another key":     hold(`"account":"` + southAccount + `","recordedAt":"2026-06-01T12:00:00Z","setBy":"signal"`),
		"no time":         hold(`"account":"` + northAccount + `","setBy":"signal"`),
		"no one set it":   hold(`"account":"` + northAccount + `","recordedAt":"2026-06-01T12:00:00Z"`),
		"unknown setter":  hold(`"account":"` + northAccount + `","recordedAt":"2026-06-01T12:00:00Z","setBy":"agent"`),
		"unsafe loop":     hold(`"account":"` + northAccount + `","recordedAt":"2026-06-01T12:00:00Z","setBy":"signal","loop":"a\u0007"`),
		"unsafe provider": hold(`"account":"` + northAccount + `","recordedAt":"2026-06-01T12:00:00Z","setBy":"signal","provider":"../x"`),
	} {
		dir := holdsDir(t)
		p := filepath.Join(dir, AccountHoldsFileName)
		if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadAccountHolds(dir); err == nil {
			t.Errorf("%s: read without an error", name)
		}
		if err := RecordAccountHold(dir, AccountHold{Account: southAccount, RecordedAt: t0, SetBy: HoldSetBySignal}); err == nil {
			t.Errorf("%s: recorded over it", name)
		}
		if _, _, err := ClearAccountHold(dir, northAccount); err == nil {
			t.Errorf("%s: cleared from it", name)
		}
		if after, err := os.ReadFile(p); err != nil || string(after) != raw {
			t.Errorf("%s: the file changed: %q %v", name, after, err)
		}
	}
}
