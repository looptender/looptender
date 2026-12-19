package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestProbeHistoryStatusDescribePrintAndJSON(t *testing.T) {
	if describeProbeHistory(nil) != nil {
		t.Fatal("expected nil status for nil probe history")
	}
	if describeProbeHistory(&state.ProbeHistory{Version: state.ProbeHistoryVersion, TotalProbes: 0}) != nil {
		t.Fatal("expected nil status for empty probe history")
	}
	var empty bytes.Buffer
	printProbeHistory(&empty, nil)
	if empty.Len() != 0 {
		t.Fatalf("expected empty print for nil probe history, got %q", empty.String())
	}
	rawEmpty, err := json.Marshal(statusOut{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawEmpty), "probeHistory") {
		t.Fatalf("probeHistory should be omitted when nil: %s", string(rawEmpty))
	}

	base := time.Date(2026, 4, 10, 9, 0, 0, 0, time.UTC)

	var unknownTokens state.ProbeHistory
	unknownTokens.Record(state.ProbeHistoryRecord{
		At:        base,
		Candidate: "acp-example",
		Tier:      "scheduled",
		Kind:      "acp",
		OK:        true,
		LatencyMs: 42,
	})
	stUnknown := describeProbeHistory(&unknownTokens)
	var b bytes.Buffer
	printProbeHistory(&b, stUnknown)
	if !strings.Contains(b.String(), "1 probe (1 ok, 0 failed; 1 scheduled); tokens unknown (since 2026-04-10)") {
		t.Fatalf("unexpected unknown-tokens output: %q", b.String())
	}
	if strings.Contains(b.String(), "$") || strings.Contains(b.String(), "est.") {
		t.Fatalf("zero-cost history must not print dollar cost: %q", b.String())
	}

	var mixed state.ProbeHistory
	mixed.Record(state.ProbeHistoryRecord{
		At:        base,
		Candidate: "claude-example",
		Tier:      "scheduled",
		Kind:      "claude",
		Model:     "claude-sonnet-4-6",
		OK:        true,
		LatencyMs: 210,
		Input:     i64p(100),
		Output:    i64p(10),
		CostUSD:   f64p(0.0025),
	})
	mixed.Record(state.ProbeHistoryRecord{
		At:         base.Add(time.Minute),
		Candidate:  "acp-example",
		Tier:       "exact",
		Kind:       "acp",
		OK:         false,
		LatencyMs:  50,
		ErrorClass: "rate_limit",
	})
	mixed.Record(state.ProbeHistoryRecord{
		At:        base.Add(2 * time.Minute),
		Candidate: "codex-example",
		Tier:      "manual",
		Kind:      "codex",
		Model:     "gpt-5.4",
		OK:        true,
		LatencyMs: 180,
		Input:     i64p(80),
		Output:    i64p(5),
	})
	stMixed := describeProbeHistory(&mixed)
	b.Reset()
	printProbeHistory(&b, stMixed)
	got := b.String()
	for _, want := range []string{
		"probe history:",
		"3 probes (2 ok, 1 failed; 1 scheduled, 1 exact, 1 manual)",
		"195 tokens (2/3 with usage)",
		"$0.0025 est. (1/3 with cost)",
		"(since 2026-04-10)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("mixed output missing %q:\n%s", want, got)
		}
	}

	rawJSON, err := json.Marshal(statusOut{ProbeHistory: stMixed})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawJSON), `"probeHistory"`) {
		t.Fatalf("expected probeHistory in status JSON: %s", string(rawJSON))
	}
}

func TestProbeHistoryFallbacksCheckDryRunAndLive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	fakeClaude := filepath.Join(dir, "fake-claude")
	script := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"OK\",\"total_cost_usd\":0.0018,\"usage\":{\"input_tokens\":45,\"output_tokens\":4}}'\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Loop: config.Loop{
			Name:     "example-loop",
			StateDir: stateDir,
		},
		FallbackSet: &config.Fallbacks{
			Probe: config.ProbePolicy{
				Timeout: config.Duration{Duration: 5 * time.Second},
				TTL:     config.Duration{Duration: time.Hour},
			},
			Redundancy: config.Redundancy{MinHealthy: 1, Span: "provider"},
			Candidates: []config.Candidate{
				{
					ID:    "claude-example",
					Agent: config.Agent{Adapter: "claude", Provider: "claude-code", Group: "claude-default", Claude: &config.Claude{CLI: fakeClaude}},
					Probe: config.Probe{Kind: "claude"},
				},
			},
		},
	}

	var stdout, stderr bytes.Buffer
	e := env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}
	if code := fallbacksCheck(e, cfg, time.Now().UTC(), "", false, false, true); code != exitOK {
		t.Fatalf("dry-run fallbacksCheck exit=%d stderr=%s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(stateDir, state.ProbeHistoryFileName)); !os.IsNotExist(err) {
		t.Fatalf("dry-run fallbacksCheck must not write %s: %v", state.ProbeHistoryFileName, err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := fallbacksCheck(e, cfg, time.Now().UTC(), "", false, false, false); code != exitOK {
		t.Fatalf("live fallbacksCheck exit=%d stderr=%s", code, stderr.String())
	}
	got, ok := state.LoadProbeHistory(stateDir)
	if !ok {
		t.Fatalf("expected %s after live fallbacksCheck", state.ProbeHistoryFileName)
	}
	if got.TotalProbes != 1 || got.ByTier["manual"] != 1 || got.ByKind["claude"] != 1 || got.Tokens.Total != 49 || got.ProbesWithCost != 1 {
		t.Fatalf("unexpected manual probe history: %+v", got)
	}

	if err := os.WriteFile(filepath.Join(stateDir, state.ProbeHistoryFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := fallbacksCheck(e, cfg, time.Now().UTC(), "", false, false, false); code != exitOK {
		t.Fatalf("corrupt probe history must not fail fallbacksCheck: exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "warning: probe history could not be recorded") {
		t.Fatalf("expected best-effort warning on stderr, got %q", stderr.String())
	}
}
