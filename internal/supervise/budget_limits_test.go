package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type headlessSendCounter struct {
	*runner.Headless
	t       *testing.T
	dir     string
	nextKey string
	nextAt  time.Time
	sends   int
}

func (c *headlessSendCounter) Send(context.Context, string, adapter.Mode) error {
	c.sends++
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		c.t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(c.dir, "exit"))
	_ = os.Remove(filepath.Join(c.dir, "stdout"))
	runJSON := `{"stopKey":"` + c.nextKey + `","pid":1,"startedAt":"` + c.nextAt.UTC().Format(time.RFC3339) + `","argv0":"absent","liveness":"lock"}`
	if err := os.WriteFile(filepath.Join(c.dir, "run.json"), []byte(runJSON), 0o600); err != nil {
		c.t.Fatal(err)
	}
	return nil
}

func finishClaudeTurn(t *testing.T, dir, stdout string) {
	t.Helper()
	for name, content := range map[string]string{"exit": "0\n", "stdout": stdout + "\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBudgetLimitsClaudeCacheTokensHoldImmediatelyAtTurnEnd(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxTokens = 10_000
	dir := filepath.Join(t.TempDir(), "claude-target")
	c := &headlessSendCounter{
		Headless: runner.NewClaude(config.Claude{CLI: "absent"}, dir),
		t:        t,
		dir:      dir,
	}

	tickAt := func(at time.Time) Result {
		o := w.opts(at)
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return c, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatalf("tick at %s: %v", at, err)
		}
		return res
	}

	c.nextKey, c.nextAt = "example-claude-cache-1", t0
	if res := tickAt(t0); res.Action != string(decide.Wake) {
		t.Fatalf("tick 1 action = %q, want wake", res.Action)
	}
	if c.sends != 1 {
		t.Fatalf("sends after tick 1 = %d, want 1", c.sends)
	}

	finishClaudeTurn(t, dir, `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000011","total_cost_usd":0.05,"usage":{"input_tokens":500,"cache_read_input_tokens":8000,"cache_creation_input_tokens":1400,"output_tokens":200}}`)

	res := tickAt(t0.Add(time.Minute))
	if res.Action != string(decide.AwaitUser) || res.Reason != decide.TokenLimitReason {
		t.Fatalf("tick 2 = (%q, %q), want (%q, %q)", res.Action, res.Reason, decide.AwaitUser, decide.TokenLimitReason)
	}
	if c.sends != 1 {
		t.Fatalf("expected no extra wake after crossing max_tokens via cache tokens, sends = %d", c.sends)
	}
	got, ok := state.LoadUsageLedger(w.dir)
	if !ok || got.Totals.TotalTokens() != 10_100 {
		t.Fatalf("usage ledger totals = (%+v, ok=%t), want TotalTokens=10100", got, ok)
	}
}

func TestBudgetLimitsClaudeCostEstimateHoldsImmediatelyAtTurnEnd(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxCostEstimate = 0.25
	dir := filepath.Join(t.TempDir(), "claude-cost-target")
	c := &headlessSendCounter{
		Headless: runner.NewClaude(config.Claude{CLI: "absent"}, dir),
		t:        t,
		dir:      dir,
	}

	tickAt := func(at time.Time) Result {
		o := w.opts(at)
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return c, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatalf("tick at %s: %v", at, err)
		}
		return res
	}

	c.nextKey, c.nextAt = "example-claude-cost-1", t0
	if res := tickAt(t0); res.Action != string(decide.Wake) {
		t.Fatalf("tick 1 action = %q, want wake", res.Action)
	}
	finishClaudeTurn(t, dir, `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000012","total_cost_usd":0.25,"usage":{"input_tokens":400,"output_tokens":100}}`)

	res := tickAt(t0.Add(time.Minute))
	if res.Action != string(decide.AwaitUser) || res.Reason != decide.CostLimitReason {
		t.Fatalf("tick 2 = (%q, %q), want (%q, %q)", res.Action, res.Reason, decide.AwaitUser, decide.CostLimitReason)
	}
	if c.sends != 1 {
		t.Fatalf("expected no extra wake after crossing max_cost_estimate, sends = %d", c.sends)
	}
}

func TestBudgetLimitsCodexCachedAndReasoningTokensHoldImmediatelyAtTurnEnd(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxTokens = 100_000
	dir := filepath.Join(t.TempDir(), "codex-budget-target")
	const sess = "00000000-0000-7000-8000-0000000000f1"
	c := &headlessSendCounter{
		Headless: runner.NewCodex(config.Codex{CLI: "absent"}, dir),
		t:        t,
		dir:      dir,
	}

	tickAt := func(at time.Time) Result {
		o := w.opts(at)
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return c, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatalf("tick at %s: %v", at, err)
		}
		return res
	}

	c.nextKey, c.nextAt = "example-codex-budget-1", t0
	if res := tickAt(t0); res.Action != string(decide.Wake) {
		t.Fatalf("tick 1 action = %q, want wake", res.Action)
	}
	finishCodexTurn(t, dir, sess, `{"input_tokens":82000,"cached_input_tokens":80000,"output_tokens":20500,"reasoning_output_tokens":20000}`)

	res := tickAt(t0.Add(time.Minute))
	if res.Action != string(decide.AwaitUser) || res.Reason != decide.TokenLimitReason {
		t.Fatalf("tick 2 = (%q, %q), want (%q, %q)", res.Action, res.Reason, decide.AwaitUser, decide.TokenLimitReason)
	}
	if c.sends != 1 {
		t.Fatalf("expected no extra wake after crossing max_tokens on Codex, sends = %d", c.sends)
	}
	got, ok := state.LoadUsageLedger(w.dir)
	if !ok || got.Totals.TotalTokens() != 102_500 {
		t.Fatalf("usage ledger totals = (%+v, ok=%t), want TotalTokens=102500", got, ok)
	}
}

func TestBudgetLimitsCodexCountsEachTokenOnceAndKeepsTheEarlierTotal(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxTokens = 150_000
	dir := filepath.Join(t.TempDir(), "codex-budget-target")
	earlier := int64(20_000)
	if err := state.RecordUsageLedger(w.dir, state.UsageLedgerEntry{At: t0.Add(-time.Hour), Target: "primary", TurnID: "example-earlier", Input: &earlier}); err != nil {
		t.Fatal(err)
	}
	c := &headlessSendCounter{Headless: runner.NewCodex(config.Codex{CLI: "absent"}, dir), t: t, dir: dir}
	c.nextKey, c.nextAt = "example-codex-once-1", t0
	for _, at := range []time.Time{t0, t0.Add(time.Minute)} {
		o := w.opts(at)
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return c, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		if at.Equal(t0) {
			finishCodexTurn(t, dir, "00000000-0000-7000-8000-0000000000f2", `{"input_tokens":82000,"cached_input_tokens":80000,"output_tokens":500,"reasoning_output_tokens":400}`)
		} else if res.Action == string(decide.AwaitUser) {
			t.Fatalf("held at a total of 102,500: %q", res.Reason)
		}
	}
	got, ok := state.LoadUsageLedger(w.dir)
	if !ok || got.Totals.TotalTokens() != 102_500 || got.Totals.CachedInput != 80_000 || got.Totals.Input != 22_000 {
		t.Fatalf("totals = %+v, ok=%t", got, ok)
	}
}

func TestBudgetLimitsDryRunDoesNotWriteUsageLedger(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxTokens = 100
	w.cfg.Loop.Limits.MaxCostEstimate = 0.01
	f := &ledgerFake{
		fakeAdapter: w.primary(decide.Observation{State: decide.Idle}),
		usage: adapter.TurnUsage{
			ID:          "turn-example-dry-1",
			Input:       i64(50),
			CachedInput: i64(200),
			CostUSD:     f64(0.50),
		},
		hasCost: true,
	}
	o := w.opts(t0)
	o.DryRun = true
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.UsageLedgerFileName)); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not write %s: %v", state.UsageLedgerFileName, err)
	}
}

func TestBudgetLimitsStopAndPauseStillWinWhenOverLimit(t *testing.T) {
	for _, mode := range []string{"pause", "stop"} {
		t.Run(mode, func(t *testing.T) {
			w := newWorld(t, true, false)
			w.cfg.Loop.Limits.MaxTokens = 100
			w.cfg.Loop.Limits.MaxCostEstimate = 0.01
			if err := state.RecordUsageLedger(w.dir, state.UsageLedgerEntry{
				At:          t0.Add(-time.Minute),
				Target:      state.Primary,
				TurnID:      "turn-example-over-1",
				CachedInput: i64(500),
				CostUSD:     f64(1.00),
			}); err != nil {
				t.Fatal(err)
			}

			ctl := control.File{Enabled: true}
			if mode == "pause" {
				ctl.Paused = true
			} else {
				ctl.Stop = true
			}
			if err := control.Save(w.dir, ctl); err != nil {
				t.Fatal(err)
			}

			p := w.primary(decide.Observation{State: decide.Idle})
			o := w.opts(t0)
			o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return p, nil }
			res, err := Tick(context.Background(), w.cfg, o)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "pause" {
				if res.Action != string(decide.None) || res.Reason != "paused" {
					t.Fatalf("pause result = (%q, %q), want (none, paused)", res.Action, res.Reason)
				}
			} else {
				if res.Action != string(decide.None) || res.Reason != "stop requested; session not running" {
					t.Fatalf("stop result = (%q, %q), want (none, stop requested; session not running)", res.Action, res.Reason)
				}
			}
		})
	}
}

func TestBudgetLimitsStopTickDoesNotWriteUsageLedger(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxTokens = 100
	if err := control.Save(w.dir, control.File{Enabled: true, Stop: true}); err != nil {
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
		t.Fatal(err)
	}
	if res.Action != string(decide.None) || res.Reason != "stop requested; session not running" {
		t.Fatalf("stop result = (%q, %q), want (none, stop requested; session not running)", res.Action, res.Reason)
	}
	if f.calls != 0 {
		t.Fatalf("stop tick called LatestTurnUsage %d times, want 0", f.calls)
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.UsageLedgerFileName)); !os.IsNotExist(err) {
		t.Fatalf("stop tick must not write %s: %v", state.UsageLedgerFileName, err)
	}

	tk := &tick{loop: w.cfg.Loop, now: t0}
	if tokens, cost := tk.settleTurnUsage(f, state.Primary, decide.Observation{State: decide.Idle}, true); tokens != 0 || cost != 0 {
		t.Fatalf("settleTurnUsage(stop=true) = (%d, %v), want (0, 0)", tokens, cost)
	}
	if f.calls != 0 {
		t.Fatalf("settleTurnUsage(stop=true) called LatestTurnUsage %d times, want 0", f.calls)
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.UsageLedgerFileName)); !os.IsNotExist(err) {
		t.Fatalf("settleTurnUsage(stop=true) must not write %s: %v", state.UsageLedgerFileName, err)
	}
}
