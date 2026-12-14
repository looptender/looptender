package decide

import (
	"strings"
	"testing"
	"time"
)

func TestACeilingHoldSaysWhichCostsAreMarked(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	records := []SpendRecord{
		{ID: "a", Route: "example-gateway", At: now, CostUSD: 3, Known: true, Marks: MarkSpend(3, PriceGuessed, CountedDifference)},
		{ID: "b", Route: "primary", At: now, CostUSD: 3, Known: true, Marks: MarkSpend(3, PriceListed, CountedVersionNotChecked)},
		{ID: "c", Route: "primary", At: now.AddDate(0, 0, -1), CostUSD: 3, Known: true, Marks: MarkSpend(3, "", "")},
	}
	const guessed, version = ", 1 turn priced by guess (may be under the real bill)", ", 1 turn counted in full, version not checked"
	for _, c := range []struct {
		name          string
		route, loop   float64
		marks, absent string
	}{
		{"the route's", 3, 100, guessed, version},
		{"the loop's", 100, 6, guessed + version, "no price basis"},
	} {
		g := GateMeteredTurn(MeteredPolicy{LoopDailyCeilingUSD: c.loop, Routes: map[string]float64{"example-gateway": c.route, "primary": 100}}, "example-gateway", SumSpend(records, now))
		if !g.Hold || !strings.HasPrefix(g.Reason, SpendCeiling+":") || !strings.Contains(g.Reason, c.marks) || strings.Contains(g.Reason, c.absent) {
			t.Errorf("%s ceiling: %+v", c.name, g)
		}
	}
}
