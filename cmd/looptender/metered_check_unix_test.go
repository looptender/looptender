//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/testexec"
)

func TestACheckOfAMeteredRouteIsAskedForByNameAndOnlyByAPerson(t *testing.T) {
	_, path := meteredFixture(t)
	dir := filepath.Dir(path)
	ran := filepath.Join(dir, "ran")
	if err := os.WriteFile(filepath.Join(dir, "fallbacks.yaml"), []byte(`version: 1
candidates:
  - id: example-gateway
    adapter: claude
    provider: claude-code
    group: example-gateway
    billing: metered
    claude: {workdir: `+dir+`, env: {CLAUDE_CONFIG_DIR: `+filepath.Join(dir, "accounts", "example-gateway")+`}}
    probe: {kind: command, command: [/usr/bin/touch, `+ran+`]}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(b), "  metered:\n", "  fallbacks: fallbacks.yaml\n  metered:\n", 1) + "      - {route: example-gateway, daily_ceiling_usd: 5}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	old := ceilingChainAgent
	defer func() { ceilingChainAgent = old }()
	for _, tc := range []struct {
		name, thread string
		chain        bool
		args         []string
		says         string
		runs         bool
	}{
		{"every route", "", false, nil, "Not checked, because a check of a metered route spends money: example-gateway", false},
		{"preview by name", "", false, []string{"--id", "example-gateway", "--dry-run"}, "it spends money", false},
		{"from a thread", "thr_example", false, []string{"--id", "example-gateway"}, "refused, nothing was run", false},
		{"below an agent", "", true, []string{"--id", "example-gateway"}, "refused, nothing was run", false},
		{"by a person", "", false, []string{"--id", "example-gateway"}, "it spends money", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, v := range completionMarkers {
				t.Setenv(v, "")
			}
			t.Setenv("BB_THREAD_ID", tc.thread)
			ceilingChainAgent = func() bool { return tc.chain }
			var out, errb bytes.Buffer
			run(context.Background(), append([]string{"fallbacks", "check", "-c", path}, tc.args...), &out, &errb)
			_, statErr := os.Stat(ran)
			if !strings.Contains(out.String()+errb.String(), tc.says) || (statErr == nil) != tc.runs {
				t.Fatalf("ran %v\n%s\n%s", statErr == nil, out.String(), errb.String())
			}
		})
	}
}

func TestClearRefusesATurnThatStillRunsAndReadsItsCostOnceItEnds(t *testing.T) {
	for _, tc := range []struct{ name, cost, says string }{
		{"ends with a cost", `,"total_cost_usd":1.25`, "ended with an estimated cost of $1.25"},
		{"ends with no cost", ``, "Cleared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, path := meteredFixture(t)
			gate, cli := filepath.Join(t.TempDir(), "gate"), filepath.Join(t.TempDir(), "claude")
			if err := os.WriteFile(gate, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			testexec.Script(t, cli, "#!/bin/sh\ncat > /dev/null\nwhile [ -e '"+gate+"' ]; do sleep 0.05; done\necho '{\"type\":\"result\",\"subtype\":\"success\",\"session_id\":\"00000000-0000-4000-8000-000000000001\""+tc.cost+"}'\n")
			agent := cfg.Loop.Agent
			claude := *agent.Claude
			claude.CLI = cli
			agent.Claude = &claude
			a, err := factory.New(agent, cfg.Loop.StateDir, "primary")
			if err != nil {
				t.Fatal(err)
			}
			var id string
			if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) (err error) {
				id, err = f.Begin("primary", time.Date(2026, 12, 13, 23, 58, 0, 0, time.UTC))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := a.Send(context.Background(), "example", adapter.ModeAuto); err != nil {
				t.Fatal(err)
			}
			code, out := runMetered(t, nil, "clear", "-c", path, "--turn", id)
			if f, _ := spendlog.Load(cfg.Loop.StateDir); code == exitOK || !strings.Contains(out, "still running") || !f.Turns[0].ClearedAt.IsZero() {
				t.Errorf("while it runs: %d %s", code, out)
			}
			if _, out := runMetered(t, nil, "show", "-c", path); !strings.Contains(out, "turn "+id+" on primary at 2026-12-13T23:58:00Z: still running") {
				t.Errorf("show: %s", out)
			}
			os.Remove(gate)
			for until := time.Now().Add(20 * time.Second); ; time.Sleep(25 * time.Millisecond) {
				if running, err := a.(meteredTurnReader).TurnRunning(); err == nil && !running {
					break
				}
				if time.Now().After(until) {
					t.Fatal("the stand-in did not finish")
				}
			}
			before, err := os.ReadFile(filepath.Join(cfg.Loop.StateDir, spendlog.FileName))
			if err != nil {
				t.Fatal(err)
			}
			if _, out := runMetered(t, nil, "show", "-c", path); strings.Contains(out, "unknown spend") != (tc.cost == "") {
				t.Errorf("show after it ended, before the next check: %s", out)
			}
			if after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, spendlog.FileName)); !bytes.Equal(before, after) {
				t.Error("show changed the spend record")
			}
			if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", id); code != exitOK || !strings.Contains(out, tc.says) {
				t.Fatalf("after it ended: %d %s", code, out)
			}
			if f, _ := spendlog.Load(cfg.Loop.StateDir); len(f.Turns) != 1 || f.Turns[0].Open || len(f.Unanswered(time.Now().AddDate(1, 0, 0))) != 0 {
				t.Fatalf("%+v", f)
			}
		})
	}
}
