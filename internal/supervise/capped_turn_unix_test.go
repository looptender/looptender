//go:build unix

package supervise

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

func TestATurnStoppedByItsSpendingCapNeverMovesTheLoop(t *testing.T) {
	for name, tc := range map[string]struct {
		own     float64
		metered bool
		cap     string
		holds   string
	}{
		"a subscription loop's own cap":  {own: 0.30, cap: "0.3"},
		"a metered loop's own lower cap": {own: 0.30, metered: true, cap: "0.3"},
		"what is left under the ceiling": {metered: true, cap: "0.40", holds: decide.SpendCeiling},
	} {
		t.Run(name, func(t *testing.T) {
			at := time.Now()
			if utc := at.UTC(); tc.holds != "" && utc.Hour() == 23 && utc.Minute() > 45 {
				t.Skip("too close to the UTC day's end for one day's sum")
			}
			w := newWorld(t, true, true)
			for _, c := range w.cfg.FallbackSet.Candidates {
				w.probeOK[c.ID] = true
			}
			w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit", "auth", "overloaded", "network"}
			bin, account := t.TempDir(), t.TempDir()
			cli, seen := filepath.Join(bin, "claude"), filepath.Join(bin, "seen")
			testexec.Script(t, cli, `#!/bin/sh
[ "$1" = --version ] && { echo '2.1.354 (Claude Code)'; exit; }
printf '%s\n' "$*" >> "`+seen+`"
cat > /dev/null
n=$(wc -l < "`+seen+`" | tr -d ' ')
echo '{"type":"result","subtype":"error_max_budget_usd","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":null,"stop_reason":"tool_use","terminal_reason":"budget_exhausted","total_cost_usd":'$((n * 42 / 100)).$((n * 42 % 100 / 10))$((n * 42 % 10))',"usage":{"input_tokens":100},"modelUsage":{"example-model":{"inputTokens":'$((n * 100))',"costUSD":0.42,"costBasis":"list"}}}'
exit 1
`)
			w.cfg.Loop.Agent = config.Agent{Adapter: "claude", Provider: "claude-code", Group: "example-account",
				Claude: &config.Claude{CLI: cli, Workdir: t.TempDir(), MaxBudgetUSD: tc.own, Env: map[string]string{"CLAUDE_CONFIG_DIR": account}}}
			if tc.metered {
				w.cfg.Loop.Agent.Billing = "metered"
				w.cfg.Loop.Metered = &config.Metered{DailyCeilingUSD: 10, Allow: []config.MeteredAllow{{Route: state.Primary, DailyCeilingUSD: 10}}}
				if tc.holds != "" {
					w.cfg.Loop.Metered.Allow[0].DailyCeilingUSD = 0.40
				}
				path, _ := config.MeteredApprovalsPath()
				if err := config.ApproveMetered(path, w.dir, config.MeteredApproval{Loop: w.cfg.Loop.Name, DailyCeilingUSD: 10,
					Routes: map[string]config.MeteredRouteApproval{state.Primary: {DailyCeilingUSD: 10, AccountDir: account}}}, 0); err != nil {
					t.Fatal(err)
				}
			}
			held := false
			for i := 0; i < 8 && !held; i++ {
				o := w.opts(at.Add(time.Duration(i) * 11 * time.Minute))
				fakes := o.NewAdapter
				o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
					if target == state.Primary {
						return factory.New(a, dir, target)
					}
					return fakes(a, dir, target)
				}
				res, err := Tick(context.Background(), w.cfg, o)
				if err != nil {
					t.Fatal(err)
				}
				if res.Target != state.Primary || res.Handoff != nil || res.Action == "handoff" {
					t.Fatalf("a turn stopped by its cap moved the loop: %+v", res)
				}
				if i > 0 && res.State == "error" && res.ErrorClass != string(decide.ErrUnknown) {
					t.Fatalf("a turn stopped by its cap was classed %q", res.ErrorClass)
				}
				if res.Action == "await_user" {
					if !strings.HasPrefix(res.Reason, tc.holds) {
						t.Fatalf("held with %q", res.Reason)
					}
					held = true
					continue
				}
				waitForCappedTurn(t, w, i+1)
			}
			if !held {
				t.Fatal("the loop never held")
			}
			b, err := os.ReadFile(seen)
			if err != nil {
				t.Fatal(err)
			}
			turns := strings.Split(strings.TrimSpace(string(b)), "\n")
			for _, argv := range turns {
				if !strings.Contains(argv, "--max-budget-usd "+tc.cap+" ") && !strings.HasSuffix(argv, "--max-budget-usd "+tc.cap) {
					t.Errorf("a turn started as %q, not capped at %s", argv, tc.cap)
				}
			}
			if tc.holds != "" && len(turns) != 1 {
				t.Errorf("%d turns started under a ceiling the first one reached", len(turns))
			}
			if shapes, ok := state.LoadUnrecognizedShapes(w.dir); ok {
				t.Errorf("a turn stopped by its cap was recorded as an unrecognized shape: %+v", shapes)
			}
		})
	}
}

func waitForCappedTurn(t *testing.T, w *world, turns int) {
	t.Helper()
	a, err := factory.New(w.cfg.Loop.Agent, w.dir, state.Primary)
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
		if obs, err := a.Observe(context.Background()); err == nil && obs.State == decide.Error {
			return
		}
	}
	t.Fatalf("turn %d did not finish", turns)
}
