package bb

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

func TestLaterBillingErrorKeepsAnEarlierRestriction(t *testing.T) {
	signal := func(code string, seq int64) *errorSignal {
		return &errorSignal{Evidence: evidence.Clean(evidence.Detail{Source: "bb_provider_error", Code: code}), Class: decide.ErrRestricted, Seq: seq}
	}
	for name, tc := range map[string]struct {
		codes []string
		want  decide.HoldScope
	}{
		"billing alone":          {[]string{"billing_error"}, decide.HoldAccount},
		"on hold, then billing":  {[]string{"account_on_hold", "billing_error"}, decide.HoldProvider},
		"billing, then on hold":  {[]string{"billing_error", "account_on_hold"}, decide.HoldProvider},
		"billing, then the same": {[]string{"billing_error", "billing_error"}, decide.HoldAccount},
	} {
		var c Cursor
		for i, code := range tc.codes {
			c.setError(signal(code, int64(i+1)))
		}
		if got := decide.RestrictionScope(c.Error.Class, c.Error.Evidence, true); got != tc.want || c.Error.Seq != int64(len(tc.codes)) {
			t.Errorf("%s: scope %q seq %d, want %q; evidence %+v", name, got, c.Error.Seq, tc.want, c.Error.Evidence)
		}
	}
}

func TestAnAccountOnHoldIsKeptOverAnAmbiguousRefusal(t *testing.T) {
	for _, codes := range [][]string{{"account_on_hold", "permission_error"}, {"permission_error", "account_on_hold"}} {
		var c Cursor
		for i, code := range codes {
			c.setError(&errorSignal{Evidence: evidence.Clean(evidence.Detail{Source: "bb_provider_error", Code: code}), Class: decide.ErrRestricted, Seq: int64(i + 1)})
		}
		if got := decide.NarrowRestriction(c.Error.Evidence, true, false); got != decide.NarrowRealRestriction {
			t.Errorf("%v: %s, evidence %+v", codes, got, c.Error.Evidence)
		}
	}
}
