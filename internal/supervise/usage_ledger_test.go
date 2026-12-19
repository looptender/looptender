package supervise

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type ledgerFake struct {
	*fakeAdapter
	usage   adapter.TurnUsage
	hasCost bool
	lastID  string
}

func (f *ledgerFake) LatestLedgerTurnUsage() (adapter.TurnUsage, bool) {
	if !f.hasCost {
		return adapter.TurnUsage{}, false
	}
	return f.usage, true
}

func (f *ledgerFake) LastTurn() (string, bool) {
	if f.lastID == "" {
		return "", true
	}
	return f.lastID, true
}

func f64(v float64) *float64 { return &v }

func TestUsageLedgerSkipsDryRunAndRecordsSettledTurnsOnce(t *testing.T) {
	w := newWorld(t, true, false)
	u := adapter.TurnUsage{
		ID:              "turn-example-ledger-1",
		Input:           i64(1200),
		CachedInput:     i64(400),
		CacheWriteInput: i64(50),
		Output:          i64(180),
		CostUSD:         f64(0.125),
	}
	f := &ledgerFake{fakeAdapter: w.primary(decide.Observation{State: decide.Idle}), usage: u, hasCost: true}

	dry := w.opts(t0)
	dry.DryRun = true
	dry.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	if _, err := Tick(context.Background(), w.cfg, dry); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.UsageLedgerFileName)); !os.IsNotExist(err) {
		t.Fatalf("dry-run created %s: %v", state.UsageLedgerFileName, err)
	}

	for i := range 2 {
		o := w.opts(t0.Add(time.Duration(i+1) * 40 * time.Minute))
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}

	got, ok := state.LoadUsageLedger(w.dir)
	if !ok {
		t.Fatal("usage ledger not recorded")
	}
	if got.Totals.TurnsWithTokens != 1 || got.Totals.TurnsWithCost != 1 || got.Totals.Input != 1200 || got.Totals.CostUSD != 0.125 {
		t.Fatalf("unexpected totals after duplicate ticks: %+v", got.Totals)
	}

	f.hasCost = false
	f.lastID = "turn-example-no-usage-2"
	for i := range 2 {
		o := w.opts(t0.Add(time.Duration(i+3) * 40 * time.Minute))
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}

	got, ok = state.LoadUsageLedger(w.dir)
	if !ok {
		t.Fatal("usage ledger missing after second turn")
	}
	if got.Totals.TurnsWithTokens != 1 || got.Totals.TurnsWithoutTokens != 1 || got.Totals.TurnsWithCost != 1 || got.Totals.TurnsWithoutCost != 1 {
		t.Fatalf("expected partial coverage 1/1, got %+v", got.Totals)
	}
}

func TestUsageLedgerRecordsActiveToIdleTransitionWithoutTurnUsage(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Active})

	o1 := w.opts(t0)
	o1.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return p, nil }
	if _, err := Tick(context.Background(), w.cfg, o1); err != nil {
		t.Fatal(err)
	}

	p.obs = decide.Observation{State: decide.Idle}
	for i := range 2 {
		o := w.opts(t0.Add(time.Duration(i+1) * 40 * time.Minute))
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return p, nil }
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}

	got, ok := state.LoadUsageLedger(w.dir)
	if !ok {
		t.Fatal("expected settled turn without TurnUsage to be recorded")
	}
	if got.Totals.TurnsWithoutTokens != 1 || got.Totals.TurnsWithoutCost != 1 || got.Totals.TurnsWithTokens != 0 || got.Totals.TurnsWithCost != 0 {
		t.Fatalf("unexpected totals: %+v", got.Totals)
	}
}

func TestUsageLedgerWriteFailureWarnsWithoutChangingDecision(t *testing.T) {
	w := newWorld(t, true, false)
	if err := os.Mkdir(filepath.Join(w.dir, state.UsageLedgerFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	f := &usageFake{
		fakeAdapter: w.primary(decide.Observation{State: decide.Idle}),
		usage:       sampleUsage,
		ok:          true,
	}
	o := w.opts(t0)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil {
		t.Fatalf("tick failed on ledger write error: %v", err)
	}
	if res.Action != string(decide.Wake) {
		t.Fatalf("action = %q, want %q", res.Action, decide.Wake)
	}
	warned := false
	for _, msg := range res.Warnings {
		if strings.Contains(msg, "usage ledger could not be recorded") {
			warned = true
			break
		}
	}
	if !warned {
		t.Fatalf("expected usage ledger warning, got warnings=%v", res.Warnings)
	}
}
