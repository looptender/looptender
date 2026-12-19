package state

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func f64(v float64) *float64 { return &v }

func TestUsageLedgerIdempotentAndAccumulation(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	first := UsageLedgerEntry{
		At:              t0,
		Target:          "primary",
		TurnID:          "turn-example-1",
		Input:           i64(1000),
		CachedInput:     i64(400),
		CacheWriteInput: i64(50),
		Output:          i64(200),
		ReasoningOutput: i64(30),
		CostUSD:         f64(0.15),
	}
	if err := RecordUsageLedger(dir, first); err != nil {
		t.Fatal(err)
	}
	if err := RecordUsageLedger(dir, first); err != nil {
		t.Fatal(err)
	}

	second := UsageLedgerEntry{
		At:          t0.Add(20 * time.Minute),
		Target:      "primary",
		TurnID:      "turn-example-2",
		Input:       i64(500),
		CachedInput: i64(100),
		Output:      i64(80),
	}
	if err := RecordUsageLedger(dir, second); err != nil {
		t.Fatal(err)
	}

	third := UsageLedgerEntry{
		At:     t0.Add(40 * time.Minute),
		Target: "fallback-a",
		TurnID: "turn-example-3",
	}
	if err := RecordUsageLedger(dir, third); err != nil {
		t.Fatal(err)
	}

	if err := RecordUsageLedger(dir, first); err != nil {
		t.Fatal(err)
	}

	got, ok := LoadUsageLedger(dir)
	if !ok {
		t.Fatal("LoadUsageLedger returned ok=false")
	}
	if got.Version != UsageLedgerVersion || len(got.Days) != 1 {
		t.Fatalf("unexpected header/days: %+v", got)
	}
	wantTotals := UsageLedgerSums{
		Input:              1500,
		CachedInput:        500,
		CacheWriteInput:    50,
		Output:             280,
		ReasoningOutput:    30,
		CostUSD:            0.15,
		TurnsWithTokens:    2,
		TurnsWithoutTokens: 1,
		TurnsWithCost:      1,
		TurnsWithoutCost:   2,
	}
	if got.Totals != wantTotals {
		t.Fatalf("Totals = %+v, want %+v", got.Totals, wantTotals)
	}
	if got.Days[0].Day != "2026-12-01" || got.Days[0].UsageLedgerSums != wantTotals {
		t.Fatalf("Days[0] = %+v, want %+v", got.Days[0], wantTotals)
	}

	raw, err := os.ReadFile(filepath.Join(dir, UsageLedgerFileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"turn-example-1", "turn-example-2", "fallback-a", "primary"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("ledger file leaked raw identifier %q: %s", forbidden, string(raw))
		}
	}

	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, UsageLedgerFileName))
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("file mode = %#o, want 0600", perm)
		}
	}
}

func TestUsageLedgerSanitizesInvalidValues(t *testing.T) {
	var l UsageLedger
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ok := l.Record(UsageLedgerEntry{
		At:      t0,
		Target:  "primary",
		TurnID:  "turn-bad-1",
		Input:   i64(-10),
		Output:  i64(MaxUsageLedgerTokens + 1),
		CostUSD: f64(math.NaN()),
	})
	if !ok {
		t.Fatal("expected turn with invalid fields to still record coverage absence")
	}
	if l.Totals.TurnsWithTokens != 0 || l.Totals.TurnsWithoutTokens != 1 || l.Totals.TurnsWithCost != 0 || l.Totals.TurnsWithoutCost != 1 || l.Totals.CostUSD != 0 {
		t.Fatalf("unexpected totals after invalid fields: %+v", l.Totals)
	}

	ok = l.Record(UsageLedgerEntry{
		At:      t0.Add(time.Minute),
		Target:  "primary",
		TurnID:  "turn-bad-2",
		Input:   i64(42),
		CostUSD: f64(math.Inf(1)),
	})
	if !ok {
		t.Fatal("expected second turn to record")
	}
	if l.Totals.Input != 42 || l.Totals.TurnsWithTokens != 1 || l.Totals.TurnsWithoutCost != 2 || l.Totals.CostUSD != 0 {
		t.Fatalf("unexpected totals after inf cost: %+v", l.Totals)
	}
}

func TestUsageLedgerPrunesRolling31Days(t *testing.T) {
	var l UsageLedger
	start := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	for i := range 35 {
		at := start.AddDate(0, 0, i)
		if !l.Record(UsageLedgerEntry{
			At:      at,
			Target:  "primary",
			TurnID:  fmt.Sprintf("turn-%02d", i),
			Input:   i64(100),
			CostUSD: f64(0.10),
		}) {
			t.Fatalf("day %d did not record", i)
		}
	}
	if len(l.Days) != UsageLedgerDaysKept {
		t.Fatalf("len(Days) = %d, want %d", len(l.Days), UsageLedgerDaysKept)
	}
	if l.Days[0].Day != "2026-11-05" || l.Days[len(l.Days)-1].Day != "2026-12-05" {
		t.Fatalf("days range = %s..%s, want 2026-11-05..2026-12-05", l.Days[0].Day, l.Days[len(l.Days)-1].Day)
	}
	if l.Totals.Input != 3500 || l.Totals.TurnsWithTokens != 35 || l.Totals.TurnsWithCost != 35 {
		t.Fatalf("totals should stay cumulative across all 35 turns, got %+v", l.Totals)
	}
	if !l.valid() {
		t.Fatalf("pruned ledger should remain valid")
	}
}

func TestUsageLedgerCorruptAndOversizedHandling(t *testing.T) {
	cases := []struct {
		name    string
		content []byte
	}{
		{"invalid json", []byte("{not-json")},
		{"unknown field", []byte(`{"version":1,"since":"2026-12-01T00:00:00Z","totals":{},"days":[],"extra":1}`)},
		{"trailing data", []byte(`{"version":1,"since":"2026-12-01T00:00:00Z","totals":{},"days":[]}{}`)},
		{"wrong version", []byte(`{"version":2,"since":"2026-12-01T00:00:00Z","totals":{},"days":[]}`)},
		{"negative input", []byte(`{"version":1,"since":"2026-12-01T00:00:00Z","totals":{"input":-1},"days":[]}`)},
		{"oversized", bytes.Repeat([]byte(" "), maxUsageLedgerBytes+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, UsageLedgerFileName), tc.content, 0o600); err != nil {
				t.Fatal(err)
			}
			if got, ok := LoadUsageLedger(dir); ok || got != nil {
				t.Fatalf("LoadUsageLedger = (%+v, %v), want (nil, false)", got, ok)
			}
			err := RecordUsageLedger(dir, UsageLedgerEntry{
				At:     time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
				Target: "primary",
				TurnID: "turn-example-1",
				Input:  i64(10),
			})
			if err == nil {
				t.Fatalf("RecordUsageLedger should fail on %s", tc.name)
			}
		})
	}
}

func TestUsageLedgerSumsTotalTokens(t *testing.T) {
	s := UsageLedgerSums{
		Input:           1000,
		CachedInput:     50000,
		CacheWriteInput: 2500,
		Output:          300,
		ReasoningOutput: 700,
	}
	if got := s.TotalTokens(); got != 54500 {
		t.Fatalf("TotalTokens() = %d, want 54500", got)
	}

	cacheOnly := UsageLedgerSums{CachedInput: 10000, CacheWriteInput: 2000}
	if got := cacheOnly.TotalTokens(); got != 12000 {
		t.Fatalf("cache-only TotalTokens() = %d, want 12000", got)
	}

	overflow := UsageLedgerSums{
		Input:           1<<63 - 10,
		CachedInput:     100,
		CacheWriteInput: 100,
		Output:          100,
		ReasoningOutput: 100,
	}
	if got := overflow.TotalTokens(); got != 1<<63-1 {
		t.Fatalf("overflow TotalTokens() = %d, want MaxInt64", got)
	}
}
