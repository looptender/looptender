//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

func TestCompletionCommandIncludesStructuredUsageInStandardAndTextWebhooks(t *testing.T) {
	for _, format := range []string{"standard", "text"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t)
			subscribeCompletion(t, f)
			if format == "text" {
				b, err := os.ReadFile(f.cfg)
				if err != nil {
					t.Fatal(err)
				}
				write(t, f.cfg, strings.Replace(string(b), "report: {events:", "report: {format: text, events:", 1), 0600)
			}
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC)
			if err := state.RecordUsageLedger(cfg.Loop.StateDir, state.UsageLedgerEntry{
				At:              at,
				Target:          "example-private-target",
				TurnID:          "example-private-turn-id",
				Input:           int64Ptr(10000),
				CachedInput:     int64Ptr(1500),
				CacheWriteInput: int64Ptr(200),
				Output:          int64Ptr(500),
				ReasoningOutput: int64Ptr(145),
				CostUSD:         float64Ptr(0.1234),
			}); err != nil {
				t.Fatal(err)
			}

			code, out, errs := f.run("complete", "--note", "fictional private evidence")
			if code != 0 {
				t.Fatalf("code=%d errs=%s", code, errs)
			}
			wantClause := "usage: 12,345 tokens (incl. cache); runner-reported cost $0.1234"
			if !strings.Contains(out, wantClause) {
				t.Fatalf("stdout missing usage clause: %q", out)
			}

			f.hooks.mu.Lock()
			if len(f.hooks.events) != 1 {
				f.hooks.mu.Unlock()
				t.Fatalf("events=%d", len(f.hooks.events))
			}
			ev := f.hooks.events[0]
			f.hooks.mu.Unlock()
			payload, err := json.Marshal(ev)
			if err != nil {
				t.Fatal(err)
			}
			s := string(payload)
			if !strings.Contains(s, wantClause) {
				t.Fatalf("payload missing usage clause: %s", s)
			}
			if strings.Contains(s, "private evidence") || strings.Contains(s, "example-private-target") || strings.Contains(s, "example-private-turn-id") {
				t.Fatalf("payload leaked private data: %s", s)
			}
			if format == "standard" {
				data, ok := ev["data"].(map[string]any)
				if !ok {
					t.Fatalf("missing data object: %#v", ev)
				}
				usage, ok := data["usage"].(map[string]any)
				if !ok {
					t.Fatalf("missing data.usage: %#v", data)
				}
				if usage["totalTokens"] != float64(12345) ||
					usage["inputTokens"] != float64(10000) ||
					usage["cachedInputTokens"] != float64(1500) ||
					usage["cacheWriteInputTokens"] != float64(200) ||
					usage["outputTokens"] != float64(500) ||
					usage["reasoningOutputTokens"] != float64(145) ||
					usage["turnsWithTokens"] != float64(1) ||
					usage["turnsWithoutTokens"] != float64(0) ||
					usage["turnsWithCost"] != float64(1) ||
					usage["turnsWithoutCost"] != float64(0) ||
					usage["costUsd"] != float64(0.1234) ||
					usage["partialCoverage"] != false {
					t.Fatalf("unexpected data.usage: %#v", usage)
				}
			}
		})
	}
}

func TestCompletionCommandTokenOnlyLedgerOmitsCostAndMarksPartialCoverage(t *testing.T) {
	f := newFixture(t)
	subscribeCompletion(t, f)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.RecordUsageLedger(cfg.Loop.StateDir, state.UsageLedgerEntry{
		At:              time.Date(2026, 4, 15, 11, 0, 0, 0, time.UTC),
		Target:          "primary",
		TurnID:          "codex-1",
		Input:           int64Ptr(2000),
		CachedInput:     int64Ptr(3000),
		CacheWriteInput: int64Ptr(100),
		Output:          int64Ptr(400),
	}); err != nil {
		t.Fatal(err)
	}
	code, out, errs := f.run("complete")
	if code != 0 {
		t.Fatalf("code=%d errs=%s", code, errs)
	}
	wantClause := "usage: 5,500 tokens (incl. cache); partial coverage"
	if !strings.Contains(out, wantClause) || strings.Contains(out, "$") {
		t.Fatalf("stdout=%q", out)
	}
	f.hooks.mu.Lock()
	if len(f.hooks.events) != 1 {
		f.hooks.mu.Unlock()
		t.Fatalf("events=%d", len(f.hooks.events))
	}
	ev := f.hooks.events[0]
	f.hooks.mu.Unlock()
	data := ev["data"].(map[string]any)
	usage := data["usage"].(map[string]any)
	if _, hasCost := usage["costUsd"]; hasCost {
		t.Fatalf("costUsd should be omitted: %#v", usage)
	}
	if usage["totalTokens"] != float64(5500) || usage["partialCoverage"] != true || usage["turnsWithoutCost"] != float64(1) {
		t.Fatalf("unexpected usage: %#v", usage)
	}
}

func TestCompletionCommandCorruptLedgerSucceedsWithoutUsage(t *testing.T) {
	f := newFixture(t)
	subscribeCompletion(t, f)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Loop.StateDir, state.UsageLedgerFileName), []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := f.run("complete")
	if code != 0 {
		t.Fatalf("code=%d errs=%s", code, errs)
	}
	if strings.Contains(out, "usage:") {
		t.Fatalf("unexpected usage in stdout: %q", out)
	}
	f.hooks.mu.Lock()
	if len(f.hooks.events) != 1 {
		f.hooks.mu.Unlock()
		t.Fatalf("events=%d", len(f.hooks.events))
	}
	ev := f.hooks.events[0]
	f.hooks.mu.Unlock()
	data := ev["data"].(map[string]any)
	if _, hasUsage := data["usage"]; hasUsage {
		t.Fatalf("corrupt ledger should omit usage: %#v", data)
	}
}

func TestCompletionCommandBBPushStaysRedactedWithUsageLedger(t *testing.T) {
	f := newFixture(t)
	cli := filepath.Join(f.dir, "push-fixture")
	argsLog := filepath.Join(f.dir, "push-args")
	t.Setenv("EXAMPLE_PUSH_ARGS", argsLog)
	t.Setenv("BB_CLI", cli)
	testexec.Script(t, cli, `#!/bin/sh
case "$1 $2" in
 'thread show') printf '%s\n' '{"thread":{"id":"thr_primary","projectId":"proj_example","environmentId":"env_example","archivedAt":null,"deletedAt":null},"environment":{"id":"env_example","projectId":"proj_example","hostId":"host_example"}}';;
 'push-notifications thread') printf '%s\n' '{"threadId":"thr_primary","own":"inherit","effective":"all","source":"global"}';;
 'push-notifications send')
  printf '%s\n' "$@" >> "$EXAMPLE_PUSH_ARGS"
  printf '%s\n' '{"ok":true,"channels":["desktop"]}';;
 *) exit 90;;
esac
`)
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	newReport := "  report:\n    format: bb-push\n    bb_push: {cli: " + jsonQuote(cli) + ", thread: thr_primary, project: proj_example, environment: env_example, host: host_example}\n"
	write(t, f.cfg, strings.Replace(string(b), "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n", newReport, 1), 0600)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.RecordUsageLedger(cfg.Loop.StateDir, state.UsageLedgerEntry{
		At:      time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC),
		Target:  "primary",
		TurnID:  "turn-1",
		Input:   int64Ptr(9999),
		CostUSD: float64Ptr(1.2345),
	}); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := f.run("complete", "--note", "fictional private note"); code != 0 {
		t.Fatalf("code=%d errs=%s", code, errs)
	}
	sent, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	s := string(sent)
	if !strings.Contains(s, "Looptender: complete") {
		t.Fatalf("missing bb-push completion title: %s", s)
	}
	if strings.Contains(s, "9,999") || strings.Contains(s, "1.2345") || strings.Contains(s, "tokens") || strings.Contains(s, "private note") {
		t.Fatalf("bb-push leaked usage or private note: %s", s)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
