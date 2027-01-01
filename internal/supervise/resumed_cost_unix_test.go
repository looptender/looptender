//go:build unix

package supervise

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

func TestALoopWithACostLimitIsHeldAtItsSessionsTotalNotBefore(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxCostEstimate = 1.15
	bin := t.TempDir()
	cli, count := filepath.Join(bin, "claude"), filepath.Join(bin, "count")
	testexec.Script(t, cli, `#!/bin/sh
[ "$1" = --version ] && { echo '2.1.358 (Claude Code)'; exit; }
cat > /dev/null
echo turn >> "`+count+`"
n=$(wc -l < "`+count+`" | tr -d ' ')
cents=$((n * 30))
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","stop_reason":"end_turn","total_cost_usd":'$((cents / 100)).$((cents % 100 / 10))$((cents % 10))',"usage":{"input_tokens":100},"modelUsage":{"example-model":{"inputTokens":'$((n * 100))',"costUSD":0.3,"costBasis":"list"}}}'
`)
	w.cfg.Loop.Agent = config.Agent{Adapter: "claude", Provider: "claude-code", Group: "example-account",
		Claude: &config.Claude{CLI: cli, Workdir: t.TempDir(), Env: map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()}}}
	at, turns := time.Now(), 0
	for i := 0; i < 20; i++ {
		o := w.opts(at.Add(time.Duration(i) * 11 * time.Minute))
		o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) { return factory.New(a, dir, target) }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		if res.Action == string(decide.AwaitUser) {
			if res.Reason != decide.CostLimitReason {
				t.Fatalf("held with %q", res.Reason)
			}
			break
		}
		if res.Action == string(decide.Wake) {
			turns++
			waitForIdleTurn(t, w, turns)
		}
	}
	ledger, ok := state.LoadUsageLedger(w.dir)
	if !ok || turns != 4 || math.Abs(ledger.Totals.CostUSD-1.2) > 1e-9 || ledger.Totals.Input != 400 || ledger.Totals.TurnsWithCost != 4 {
		t.Fatalf("held after %d turns with %+v, want 4 turns and the session's own total of 1.20", turns, ledger)
	}
}

func waitForIdleTurn(t *testing.T, w *world, turns int) {
	t.Helper()
	a, err := factory.New(w.cfg.Loop.Agent, w.dir, state.Primary)
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(w.cfg.Loop.Agent.Claude.CLI), "count"))
		if len(b) < turns*len("turn\n") {
			continue
		}
		if obs, err := a.Observe(context.Background()); err == nil && obs.State == decide.Idle {
			return
		}
	}
	t.Fatal("turn " + strconv.Itoa(turns) + " did not finish")
}
