package accounts

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	evdetail "github.com/looptender/looptender/internal/evidence"
)

var narrowT0 = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func refuse(t *testing.T, dir, loop, account, code string, after time.Duration) {
	t.Helper()
	ev := evdetail.Detail{Source: "claude_result", Code: code, HTTPStatus: evdetail.Number(403)}
	if err := RecordProviderRestriction(dir, ProviderRestriction{Provider: "claude-code", RecordedAt: narrowT0.Add(after), Loop: loop, Evidence: &ev, Account: account}); err != nil {
		t.Fatal(err)
	}
}

func holdState(t *testing.T, dir string) (restricted bool, holds map[string]AccountHold) {
	t.Helper()
	f, err := LoadProviderRestrictions(dir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := LoadAccountHolds(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, restricted = ProviderRestrictionFor(f, "claude-code")
	return restricted, h.Holds
}

func TestNarrowHoldsOnlyTheRefusedAccount(t *testing.T) {
	dir := holdsDir(t)
	refuse(t, dir, "orchard-export", northAccount, "permission_error", 0)
	refuse(t, dir, "orchard-notes", northAccount, "forbidden", time.Hour)
	if n, err := ReviewNarrowing(dir, "claude"); err != nil || n.Verdict != decide.NarrowAllowed || n.Narrowed || n.Restriction.Account != northAccount {
		t.Fatalf("review: %+v %v", n, err)
	}
	if restricted, holds := holdState(t, dir); !restricted || len(holds) != 0 {
		t.Fatalf("the review changed something: %v %+v", restricted, holds)
	}
	if n, err := NarrowProviderRestriction(dir, "claude-code", southAccount); err != nil || n.Narrowed {
		t.Fatalf("another account: %+v %v", n, err)
	}
	if restricted, holds := holdState(t, dir); !restricted || len(holds) != 0 {
		t.Fatalf("naming another account changed something: %v %+v", restricted, holds)
	}
	if n, err := NarrowProviderRestriction(dir, "claude-code", northAccount); err != nil || !n.Narrowed {
		t.Fatalf("narrow: %+v %v", n, err)
	}
	restricted, holds := holdState(t, dir)
	h := holds[northAccount]
	if restricted || len(holds) != 1 || h.SetBy != HoldSetByPerson || h.Loop != "orchard-export" || !h.RecordedAt.Equal(narrowT0) || h.Evidence == nil || h.Evidence.Code != "permission_error" {
		t.Fatalf("after: restricted=%v holds=%+v", restricted, holds)
	}
	if n := releasedProviderRestrictionsReader(t, dir); n != 0 {
		t.Fatalf("v0.6.0 reads %d restrictions, want 0", n)
	}
	if n, err := NarrowProviderRestriction(dir, "claude-code", northAccount); err != nil || n.Found || n.Narrowed {
		t.Fatalf("nothing left to narrow: %+v %v", n, err)
	}
}

func TestNarrowIsRefusedAfterAWiderRefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		account, code string
		want          decide.NarrowVerdict
	}{
		"another account refused":        {southAccount, "permission_error", decide.NarrowSeveralAccounts},
		"a route with no stated account": {"", "permission_error", decide.NarrowSeveralAccounts},
		"the same account on hold":       {northAccount, "account_on_hold", decide.NarrowRealRestriction},
	} {
		t.Run(name, func(t *testing.T) {
			dir := holdsDir(t)
			refuse(t, dir, "orchard-export", northAccount, "permission_error", 0)
			refuse(t, dir, "orchard-docs", tc.account, tc.code, time.Hour)
			refuse(t, dir, "orchard-notes", northAccount, "permission_error", 2*time.Hour)
			n, err := NarrowProviderRestriction(dir, "claude-code", northAccount)
			if err != nil || n.Narrowed || n.Verdict != tc.want || n.Restriction.Account != northAccount || n.Restriction.Loop != "orchard-export" {
				t.Fatalf("%+v %v", n, err)
			}
			if restricted, holds := holdState(t, dir); !restricted || len(holds) != 0 {
				t.Fatalf("restricted=%v holds=%+v", restricted, holds)
			}
			if n := releasedProviderRestrictionsReader(t, dir); n != 1 {
				t.Fatalf("v0.6.0 reads %d restrictions, want 1", n)
			}
		})
	}
}

func TestNarrowWithNoAccountOrAnUnreadableRecordChangesNothing(t *testing.T) {
	dir := holdsDir(t)
	refuse(t, dir, "orchard-export", "", "permission_error", 0)
	if n, err := NarrowProviderRestriction(dir, "claude-code", northAccount); err != nil || n.Narrowed || n.Verdict != decide.NarrowNoAccount {
		t.Fatalf("%+v %v", n, err)
	}
	if err := os.WriteFile(filepath.Join(dir, AccountHoldsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := NarrowProviderRestriction(dir, "claude-code", northAccount); err == nil || n.Narrowed {
		t.Fatalf("unreadable: %+v %v", n, err)
	}
	if got := restrictionOf(t, dir, "claude-code"); got.Provider == "" {
		t.Fatal("the restriction is gone")
	}
}
