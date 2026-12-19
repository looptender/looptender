package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func i64p(n int64) *int64     { return &n }
func f64p(v float64) *float64 { return &v }

func TestDescribeAndPrintUsageLedger(t *testing.T) {
	if describeUsageLedger(nil) != nil {
		t.Fatal("expected nil status for nil ledger")
	}
	var empty bytes.Buffer
	printUsageLedger(&empty, nil)
	if empty.Len() != 0 {
		t.Fatalf("expected empty output for nil ledger, got %q", empty.String())
	}

	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	var full state.UsageLedger
	full.Record(state.UsageLedgerEntry{
		At:              t0,
		Target:          "primary",
		TurnID:          "turn-example-1",
		Input:           i64p(2000),
		CachedInput:     i64p(1000),
		CacheWriteInput: i64p(100),
		Output:          i64p(250),
		CostUSD:         f64p(0.1234),
	})
	fullOut := describeUsageLedger(&full)
	var b bytes.Buffer
	printUsageLedger(&b, fullOut)
	gotFull := b.String()
	for _, want := range []string{
		"usage ledger:",
		"input 2,000, cached input 1,000, cache write input 100, output 250 tokens",
		"cost $0.1234 (runner-reported)",
		"since 2026-12-10",
		"diagnostic only, no decision uses it",
	} {
		if !strings.Contains(gotFull, want) {
			t.Errorf("full output missing %q:\n%s", want, gotFull)
		}
	}
	if strings.Contains(gotFull, "partial coverage") {
		t.Errorf("full output unexpectedly mentioned partial coverage:\n%s", gotFull)
	}

	var partial state.UsageLedger
	partial.Record(state.UsageLedgerEntry{
		At:     t0,
		Target: "primary",
		TurnID: "turn-example-codex-1",
		Input:  i64p(500),
		Output: i64p(40),
	})
	partial.Record(state.UsageLedgerEntry{
		At:     t0.Add(time.Hour),
		Target: "primary",
		TurnID: "turn-example-bare-2",
	})
	partialOut := describeUsageLedger(&partial)
	b.Reset()
	printUsageLedger(&b, partialOut)
	gotPartial := b.String()
	if strings.Contains(gotPartial, "$") {
		t.Errorf("ledger with zero cost turns must not print dollar cost:\n%s", gotPartial)
	}
	for _, want := range []string{
		"input 500, output 40 tokens",
		"partial coverage: 1 turn without tokens, 2 turns without cost",
	} {
		if !strings.Contains(gotPartial, want) {
			t.Errorf("partial output missing %q:\n%s", want, gotPartial)
		}
	}

	raw, err := json.Marshal(partialOut)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"lastTurnKey", "recentTurnKeys", "turn-example-"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("status JSON leaked %q: %s", forbidden, string(raw))
		}
	}
}
