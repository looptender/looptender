package accounts

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An unreadable quota cache still checks the binding: the card says it needs
// review where the binding does not hold, and does not where it does.
func TestUnreadableQuotaCacheStillChecksTheBinding(t *testing.T) {
	dir, e, env := quotaFixture(t)
	if err := os.WriteFile(filepath.Join(dir, QuotaName), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir)
	now := time.Now().UTC()
	for _, tc := range []struct {
		name    string
		env     []string
		unbound bool
	}{
		{"same environment", env, false},
		{"another key", []string{"HOME=/example", "OPENAI_API_KEY=fictional-other"}, true},
	} {
		q := QuotaViews(dir, f, tc.env, now)[e.ID]
		if q.Reason != "cache_unavailable" || q.State != "unavailable" || q.unbound != tc.unbound {
			t.Errorf("%s: %+v", tc.name, q)
		}
		v := Project(f, now)
		AttachQuota(&v, QuotaViews(dir, f, tc.env, now))
		if got := v.Cards[0].Status.State == StatusNeedsReview; got != tc.unbound {
			t.Errorf("%s: status %+v", tc.name, v.Cards[0].Status)
		}
	}
}
