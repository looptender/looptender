//go:build unix

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestUsageLedgerStatusSurfacesWhenPresent(t *testing.T) {
	f := newFixture(t)
	f.run("enable")

	_, outBefore, _ := f.run("status", "--json")
	var mBefore map[string]json.RawMessage
	if err := json.Unmarshal([]byte(outBefore), &mBefore); err != nil {
		t.Fatal(err)
	}
	if _, exists := mBefore["usageLedger"]; exists {
		t.Fatalf("usageLedger should be omitted before any ledger exists: %s", outBefore)
	}

	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	if err := state.RecordUsageLedger(filepath.Join(f.dir, "state"), state.UsageLedgerEntry{
		At:      t0,
		Target:  "primary",
		TurnID:  "turn-example-status-1",
		Input:   i64p(1500),
		Output:  i64p(300),
		CostUSD: f64p(0.25),
	}); err != nil {
		t.Fatal(err)
	}

	_, outAfter, _ := f.run("status", "--json")
	var mAfter map[string]json.RawMessage
	if err := json.Unmarshal([]byte(outAfter), &mAfter); err != nil {
		t.Fatal(err)
	}
	rawLedger, exists := mAfter["usageLedger"]
	if !exists {
		t.Fatalf("usageLedger missing from status --json: %s", outAfter)
	}
	var got usageLedgerStatus
	if err := json.Unmarshal(rawLedger, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != state.UsageLedgerVersion || got.Totals.Input != 1500 || got.Totals.Output != 300 || got.Totals.CostUSD != 0.25 || len(got.Days) != 1 {
		t.Fatalf("unexpected usageLedger JSON: %+v", got)
	}

	_, text, _ := f.run("status")
	if !strings.Contains(text, "usage ledger: input 1,500, output 300 tokens; cost $0.2500 (runner-reported)") {
		t.Fatalf("status text missing usage ledger line:\n%s", text)
	}
}

func TestTheUsageLedgerLineNamesTheLimitsThatUseIt(t *testing.T) {
	for _, tc := range []struct{ name, limits, want string }{
		{"neither", "", "diagnostic only, no decision uses it"},
		{"another limit", "{max_sends: 5}", "diagnostic only, no decision uses it"},
		{"tokens", "{max_tokens: 1000}", "the limit max_tokens uses it"},
		{"cost", "{max_cost_estimate: 2.5}", "the limit max_cost_estimate uses it"},
		{"both", "{max_tokens: 1000, max_cost_estimate: 2.5}", "the limits max_tokens and max_cost_estimate use it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if tc.limits != "" {
				f.edit("  state_dir: state\n", "  state_dir: state\n  limits: "+tc.limits+"\n")
			}
			at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
			if err := state.RecordUsageLedger(filepath.Join(f.dir, "state"), state.UsageLedgerEntry{At: at, Target: "primary", TurnID: "turn-example-1", Input: i64p(100)}); err != nil {
				t.Fatal(err)
			}
			_, text, errs := f.run("status")
			want := "usage ledger: input 100 tokens; partial coverage: 1 turn without cost (since 2026-12-11); " + tc.want + "\n"
			if !strings.Contains(text, want) {
				t.Fatalf("status lacks %q:\n%s%s", want, text, errs)
			}
		})
	}
}
