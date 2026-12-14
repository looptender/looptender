//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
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
	for _, tc := range []struct{ name, cost, says, shows, basis string }{
		{"ends with a cost", `,"usage":{"input_tokens":100},"total_cost_usd":1.25,"modelUsage":{"example-model":{"costUSD":1.25,"costBasis":"list"}}`, "ended with an estimated cost of $1.25, which now counts", "an estimated $1.25 of $5.00\n", decide.PriceListed},
		{"ends with a guessed cost", `,"usage":{"input_tokens":100},"total_cost_usd":1.25,"modelUsage":{"example-model":{"costUSD":1.25,"costBasis":"unknown"}}`, "ended with an estimated cost of $1.25, priced by guess (may be under the real bill), which now counts", "at least an estimated $1.25 of $5.00, 1 turn priced by guess (may be under the real bill)\n", decide.PriceGuessed},
		{"ends with no price basis", `,"usage":{"input_tokens":100},"total_cost_usd":1.25`, "ended with an estimated cost of $1.25, with no price basis reported (may be under the real bill), which now counts", "at least an estimated $1.25 of $5.00, 1 turn with no price basis reported (may be under the real bill)\n", decide.PriceNotReported},
		{"ends with no usage reported", `,"total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{"example-model":{"costUSD":0,"costBasis":"unknown"}}`, "Cleared", "unknown spend: the endpoint reported no usage for this turn", ""},
		{"ends with no cost", ``, "Cleared", "unknown spend", ""},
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
			if _, out := runMetered(t, nil, "show", "-c", path); !strings.Contains(out, "  a turn on primary at 2026-12-13T23:58:00Z: still running\n") {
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
			if _, out := runMetered(t, nil, "show", "-c", path); strings.Contains(out, "unknown spend") != (tc.basis == "") || !strings.Contains(out, tc.shows) {
				t.Errorf("show after it ended, before the next check: %s", out)
			}
			if after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, spendlog.FileName)); !bytes.Equal(before, after) {
				t.Error("show changed the spend record")
			}
			if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", id); code != exitOK || !strings.Contains(out, tc.says) {
				t.Fatalf("after it ended: %d %s", code, out)
			}
			if f, _ := spendlog.Load(cfg.Loop.StateDir); len(f.Turns) != 1 || f.Turns[0].Open || f.Turns[0].Basis != tc.basis || len(f.Unanswered(time.Now().AddDate(1, 0, 0))) != 0 {
				t.Fatalf("%+v", f)
			}
		})
	}
}

func standInTurn(t *testing.T, cfg *config.Config, cost string) (a adapter.Adapter, finish func()) {
	t.Helper()
	gate, cli := filepath.Join(t.TempDir(), "gate"), filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testexec.Script(t, cli, "#!/bin/sh\ncat > /dev/null\nwhile [ -e '"+gate+"' ]; do sleep 0.05; done\necho '{\"type\":\"result\",\"subtype\":\"success\",\"session_id\":\"00000000-0000-4000-8000-000000000001\""+cost+"}'\n")
	agent := cfg.Loop.Agent
	claude := *agent.Claude
	claude.CLI = cli
	agent.Claude = &claude
	a, err := factory.New(agent, cfg.Loop.StateDir, "primary")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Send(context.Background(), "example", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	return a, func() {
		os.Remove(gate)
		for until := time.Now().Add(20 * time.Second); ; time.Sleep(25 * time.Millisecond) {
			if running, err := a.(meteredTurnReader).TurnRunning(); err == nil && !running {
				return
			}
			if time.Now().After(until) {
				t.Fatal("the stand-in did not finish")
			}
		}
	}
}

func TestAnOlderLostTurnStaysShownWhileAnotherRuns(t *testing.T) {
	cfg, path := meteredFixture(t)
	if code, out := runMetered(t, nil, "approve", "-c", path); code != exitOK {
		t.Fatal(out)
	}
	a, finish := standInTurn(t, cfg, `,"usage":{"input_tokens":100},"total_cost_usd":1.25`)
	defer finish()
	turn, _ := a.(meteredTurnReader).LastTurn()
	now := time.Now().UTC()
	var lost, running string
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) (err error) {
		if lost, err = f.Begin("primary", now.Add(-time.Hour)); err != nil {
			return err
		}
		running, err = f.Begin("primary", now.Add(-time.Minute))
		f.Tag(running, turn)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	text, st, _, doctor := statusViews(t, path)
	var o, e bytes.Buffer
	run(context.Background(), []string{"metered", "show", "-c", path}, &o, &e)
	show := o.String()
	for name, s := range map[string]string{"status": text, "metered show": show} {
		if !strings.Contains(s, "no turn starts: spend_unknown") || !strings.Contains(s, "at least an estimated $0.00 of $5.00, 1 turn unknown, 1 turn running") || !strings.Contains(s, "turn "+lost+" on primary") || strings.Contains(s, running) || strings.Count(s, ": still running") != 1 {
			t.Errorf("%s:\n%s", name, s)
		}
	}
	if doctorLevel(t, doctor, "routes.primary.metered") != "warning" || len(st.Metered.Turns) != 2 || !st.Metered.Turns[0].Unknown || st.Metered.Turns[0].Running || !st.Metered.Turns[1].Running {
		t.Errorf("%+v\n%s", st.Metered, doctor)
	}
	if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", running); code == exitOK || !strings.Contains(out, "still running") {
		t.Errorf("clearing the running turn: %d %s", code, out)
	}
	if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", lost); code != exitOK || !strings.Contains(out, "Cleared "+lost) {
		t.Fatalf("clearing the lost turn while another runs: %d %s", code, out)
	}
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error { f.Drop(lost); return nil }); err != nil {
		t.Fatal(err)
	}
	text, _, _, doctor = statusViews(t, path)
	if want := "at least an estimated $0.00 of $5.00, 1 turn running"; strings.Contains(text, "no turn starts") || !strings.Contains(text, want) || !strings.Contains(doctor, want) || doctorLevel(t, doctor, "routes.primary.metered") != "ok" {
		t.Errorf("one running turn:\n%s\n%s", text, doctor)
	}
}

func TestEveryTurnIDShownIsInTheRecordAndClearTakesIt(t *testing.T) {
	cfg, path := meteredFixture(t)
	_, finish := standInTurn(t, cfg, "")
	finish()
	var lost string
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) (err error) {
		lost, err = f.Begin("primary", time.Now().UTC().Add(time.Minute))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var first, second, e bytes.Buffer
	run(context.Background(), []string{"status", "-c", path, "--json"}, &first, &e)
	run(context.Background(), []string{"status", "-c", path, "--json"}, &second, &e)
	var st, again statusOut
	if json.Unmarshal(first.Bytes(), &st) != nil || json.Unmarshal(second.Bytes(), &again) != nil || len(st.Metered.Turns) != 2 || st.Metered.TurnsUnknown != 2 {
		t.Fatalf("%s", first.String())
	}
	_, show := runMetered(t, nil, "show", "-c", path)
	if !strings.Contains(show, "a turn on primary at") || !strings.Contains(show, "unknown spend, not in the record until the next check") {
		t.Errorf("show: %s", show)
	}
	ids := 0
	for i, row := range st.Metered.Turns {
		if row.ID != again.Metered.Turns[i].ID {
			t.Errorf("two reads name one turn differently: %s and %s", row.ID, again.Metered.Turns[i].ID)
		}
		if row.ID == "" {
			continue
		}
		ids++
		if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", row.ID); code != exitOK || row.ID != lost {
			t.Errorf("clear %s: %d %s", row.ID, code, out)
		}
	}
	if ids != 1 {
		t.Errorf("%d IDs shown, one turn is in the record", ids)
	}
}
