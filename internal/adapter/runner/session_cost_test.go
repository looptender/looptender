//go:build unix

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testexec"
)

func claudeResultWith(session, cost string, turnTokens, sessionTokens int) string {
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"session_id":%q%s,"usage":{"input_tokens":%d},"modelUsage":{"example-model":{"inputTokens":%d}}}`, session, cost, turnTokens, sessionTokens)
}

func TestAResumedTurnCountsOnlyItsOwnCost(t *testing.T) {
	const a, b = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	bin, dir := t.TempDir(), t.TempDir()
	cli, answer := filepath.Join(bin, "claude"), filepath.Join(bin, "answer")
	testexec.Script(t, cli, "#!/bin/sh\ncat > /dev/null\ncat '"+answer+"'\n")
	for i, c := range []struct {
		name, result string
		want         float64
		known        bool
	}{
		{"the first turn", claudeResultWith(a, `,"total_cost_usd":0.21`, 100, 100), 0.21, true},
		{"a running total", claudeResultWith(a, `,"total_cost_usd":0.42`, 100, 200), 0.21, true},
		{"no cost reported", claudeResultWith(a, ``, 100, 300), 0, false},
		{"after an unknown turn", claudeResultWith(a, `,"total_cost_usd":0.9`, 100, 400), 0.48, true},
		{"nothing more spent", claudeResultWith(a, `,"total_cost_usd":0.9`, 0, 400), 0, true},
		{"a cost of its own, with tokens of its own", claudeResultWith(a, `,"total_cost_usd":1.5`, 300, 300), 1.5, true},
		{"less than before", claudeResultWith(a, `,"total_cost_usd":0.3`, 100, 900), 0.3, true},
		{"another session", claudeResultWith(b, `,"total_cost_usd":5`, 100, 2000), 5, true},
		{"no token counts", `{"type":"result","subtype":"success","session_id":"` + b + `","total_cost_usd":6}`, 6, true},
		{"after no token counts", claudeResultWith(b, `,"total_cost_usd":7`, 100, 3000), 7, true},
		{"a guessed price", `{"type":"result","subtype":"success","session_id":"` + b + `","total_cost_usd":7.5,"usage":{"input_tokens":100},"modelUsage":{"example-model":{"inputTokens":3100,"costBasis":"unknown"}}}`, 0.5, true},
	} {
		if err := os.WriteFile(answer, []byte(c.result+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		h := NewClaude(config.Claude{CLI: cli, Workdir: bin}, dir)
		if err := h.Send(context.Background(), "example", adapter.ModeAuto); err != nil {
			t.Fatal(err)
		}
		waitForTurn(t, h)
		s, ok := NewClaude(config.Claude{CLI: cli, Workdir: bin}, dir).LatestTurnSpend()
		if !ok || s.Guessed != strings.Contains(c.result, "unknown") || (s.CostUSD != nil) != c.known || (c.known && math.Abs(*s.CostUSD-c.want) > 1e-9) {
			cost := "none"
			if s.CostUSD != nil {
				cost = fmt.Sprint(*s.CostUSD)
			}
			t.Errorf("turn %d, %s: %s, want %v", i+1, c.name, cost, c.want)
		}
	}
}

func TestAGuessedPriceIsReadFromTheTurnsOwnModels(t *testing.T) {
	for _, c := range []struct {
		models string
		want   bool
	}{
		{`{"example-model":{"costUSD":0.2,"costBasis":"list"}}`, false},
		{`{"example-model":{"costUSD":0.2,"costBasis":"unknown"}}`, true},
		{`{"example-model":{"costUSD":0.2,"costBasis":"list"},"example-other":{"costUSD":0.1,"costBasis":"unknown"}}`, true},
		{`{"example-earlier":{"costUSD":0.2},"example-model":{"costUSD":0.2,"costBasis":"list"}}`, false},
		{`null`, false},
		{`"unreadable"`, false},
	} {
		r := claudeSpec.Read(Status{Phase: Finished, Stdout: []byte(`{"type":"result","subtype":"success","session_id":"example","total_cost_usd":0.2,"modelUsage":` + c.models + `}`)})
		if r.CostGuessed != c.want || r.CostUSD == nil {
			t.Errorf("%s: %+v", c.models, r)
		}
	}
}

func TestASendThatDoesNotStartLeavesTheLastTurnsCostAlone(t *testing.T) {
	const session = "00000000-0000-4000-8000-000000000001"
	bin, dir := t.TempDir(), t.TempDir()
	cli, answer := filepath.Join(bin, "claude"), filepath.Join(bin, "answer")
	testexec.Script(t, cli, "#!/bin/sh\ncat > /dev/null\ncat '"+answer+"'\n")
	h := NewClaude(config.Claude{CLI: cli, Workdir: bin}, dir)
	for i := 1; i <= 2; i++ {
		if err := os.WriteFile(answer, []byte(claudeResultWith(session, fmt.Sprintf(`,"total_cost_usd":%v`, float64(i)), 100, 100*i)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := h.Send(context.Background(), "example", adapter.ModeAuto); err != nil {
			t.Fatal(err)
		}
		waitForTurn(t, h)
	}
	for i := 0; i < 2; i++ {
		broken := NewClaude(config.Claude{CLI: cli, Workdir: filepath.Join(bin, "absent")}, dir)
		if err := broken.Send(context.Background(), "example", adapter.ModeAuto); err == nil {
			t.Fatal("a turn started in a folder that does not exist")
		}
		if s, ok := h.LatestTurnSpend(); !ok || s.CostUSD == nil || *s.CostUSD != 1 {
			t.Fatalf("after failed send %d: %+v %v", i+1, s, ok)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, sessionCostFile))
	var kept []sessionCost
	if err != nil || json.Unmarshal(b, &kept) != nil || len(kept) != 2 {
		t.Fatalf("%v %s", err, b)
	}
}

func waitForTurn(t *testing.T, h *Headless) {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if running, err := h.TurnRunning(); err == nil && !running {
			return
		}
		if time.Now().After(until) {
			t.Fatal("the turn did not finish")
		}
	}
}
