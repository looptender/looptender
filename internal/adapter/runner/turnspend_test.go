//go:build unix

package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testexec"
)

func TestClaudeCostReadsOnlyATypedAmount(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		want        float64
		known       bool
	}{
		{"an amount", `,"total_cost_usd":0.0421`, 0.0421, true},
		{"nothing spent", `,"total_cost_usd":0`, 0, true},
		{"absent", ``, 0, false},
		{"null", `,"total_cost_usd":null`, 0, false},
		{"a string", `,"total_cost_usd":"0.04"`, 0, false},
		{"negative", `,"total_cost_usd":-1`, 0, false},
		{"too large", `,"total_cost_usd":1e999`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := ParseClaudeResult([]byte(`{"type":"result","subtype":"success","session_id":"example"` + tc.field + `}`))
			if !ok {
				t.Fatal("an unreadable cost made the whole result unreadable")
			}
			if c := r.cost(); (c != nil) != tc.known || (c != nil && *c != tc.want) {
				t.Fatalf("%v", c)
			}
		})
	}
}

func TestClaudeTurnSpendAndCap(t *testing.T) {
	bin := t.TempDir()
	cli := filepath.Join(bin, "claude")
	testexec.Script(t, cli, `#!/bin/sh
cat > /dev/null
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","total_cost_usd":0.25,"usage":{"input_tokens":100}}'
`)
	for _, tc := range []struct {
		own  float64
		want string
	}{{0, "3.50"}, {9, "3.50"}, {1.5, "1.5"}} {
		h := NewClaude(config.Claude{CLI: cli, Workdir: bin, MaxBudgetUSD: tc.own}, t.TempDir())
		if _, ok := h.LatestTurnSpend(); ok {
			t.Fatal("spend before any turn")
		}
		h.CapTurn(3.5)
		args := h.Args()
		if i := slices.Index(args, "--max-budget-usd"); i < 0 || args[i+1] != tc.want {
			t.Fatalf("own %v: %v", tc.own, args)
		}
		if err := h.Send(context.Background(), "example", adapter.ModeAuto); err != nil {
			t.Fatal(err)
		}
		for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if obs, err := h.Observe(context.Background()); err == nil && obs.State == decide.Idle {
				break
			}
			if time.Now().After(until) {
				t.Fatal("the turn did not finish")
			}
		}
		id, _ := h.LastTurn()
		if s, ok := h.LatestTurnSpend(); !ok || s.ID != id || s.CostUSD == nil || *s.CostUSD != 0.25 || s.EndedAt.IsZero() {
			t.Fatalf("%+v %v", s, ok)
		}
	}
}

func TestNoCostIsReadFromATurnThatCrashedOrWhoseOutputWasNotRead(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	cli := filepath.Join(bin, "claude")
	testexec.Script(t, cli, `#!/bin/sh
cat > /dev/null
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","total_cost_usd":0.25,"usage":{"input_tokens":100}}'
`)
	h := NewClaude(config.Claude{CLI: cli, Workdir: bin}, dir)
	if err := h.Send(context.Background(), "example", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if running, err := h.TurnRunning(); err == nil && !running {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the turn did not finish")
		}
	}
	if s, ok := h.LatestTurnSpend(); !ok || s.CostUSD == nil {
		t.Fatalf("setup %+v %v", s, ok)
	}
	limited, spec := *h, *h.spec
	spec.MaxOutput = 10
	limited.spec = &spec
	if s, ok := limited.LatestTurnSpend(); !ok || s.CostUSD != nil {
		t.Fatalf("output over the limit: %+v %v", s, ok)
	}
	if err := os.Remove(filepath.Join(dir, "exit")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rec Record
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Abandoned = true
	b, _ = json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, "run.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := h.dir.Status(); err != nil || st.Phase != Crashed || len(st.Stdout) == 0 {
		t.Fatalf("setup: %+v %v", st, err)
	}
	if s, ok := h.LatestTurnSpend(); !ok || s.CostUSD != nil {
		t.Fatalf("a crashed turn: %+v %v", s, ok)
	}
}
