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

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

type captureReporter struct {
	events  []report.Event
	dropped []report.Event
}

func (c *captureReporter) Report(_ context.Context, e report.Event) error {
	c.events = append(c.events, e)
	return nil
}

func (c *captureReporter) Dropped(e report.Event) error {
	c.dropped = append(c.dropped, e)
	return nil
}

func int64Ptr(v int64) *int64       { return &v }
func float64Ptr(v float64) *float64 { return &v }

func TestCompletionUsageEnrichmentFullTokensAndCost(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	if err := state.RecordUsageLedger(dir, state.UsageLedgerEntry{
		At:              at,
		Target:          "example-target-secret-path",
		TurnID:          "turn-secret-1",
		Input:           int64Ptr(10000),
		CachedInput:     int64Ptr(1500),
		CacheWriteInput: int64Ptr(200),
		Output:          int64Ptr(500),
		ReasoningOutput: int64Ptr(145),
		CostUSD:         float64Ptr(0.1234),
	}); err != nil {
		t.Fatal(err)
	}
	cap := &captureReporter{}
	r := withCompletionUsage(cap, dir)
	origData := map[string]any{"basis": "explicit_declaration", "verification": "not_recorded"}
	ev := report.Event{
		Type: "complete",
		Loop: "example-loop",
		At:   at,
		Text: "example-loop: completion declared; keepgoing has not independently verified success.",
		Data: origData,
	}
	if err := r.Report(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if _, mutated := origData["usage"]; mutated {
		t.Fatal("caller event Data map was mutated")
	}
	if len(cap.events) != 1 {
		t.Fatalf("events=%d", len(cap.events))
	}
	got := cap.events[0]
	wantClause := "usage: 12,345 tokens (incl. cache); runner-reported cost $0.1234"
	if !strings.HasSuffix(got.Text, " "+wantClause) {
		t.Fatalf("text=%q, want suffix %q", got.Text, wantClause)
	}
	if strings.Contains(got.Text, "partial coverage") {
		t.Fatalf("unexpected partial coverage: %q", got.Text)
	}
	usage, ok := got.Data["usage"].(map[string]any)
	if !ok {
		t.Fatalf("missing usage map: %#v", got.Data)
	}
	if usage["totalTokens"] != int64(12345) ||
		usage["inputTokens"] != int64(10000) ||
		usage["cachedInputTokens"] != int64(1500) ||
		usage["cacheWriteInputTokens"] != int64(200) ||
		usage["outputTokens"] != int64(500) ||
		usage["reasoningOutputTokens"] != int64(145) ||
		usage["turnsWithTokens"] != 1 ||
		usage["turnsWithoutTokens"] != 0 ||
		usage["turnsWithCost"] != 1 ||
		usage["turnsWithoutCost"] != 0 ||
		usage["partialCoverage"] != false ||
		usage["costUsd"] != 0.1234 {
		t.Fatalf("unexpected usage map: %#v", usage)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "example-target-secret-path") || strings.Contains(string(raw), "turn-secret-1") {
		t.Fatalf("leaked internal identifier: %s", raw)
	}

	var out bytes.Buffer
	printCompletionUsage(&out, dir)
	if strings.TrimSpace(out.String()) != wantClause {
		t.Fatalf("stdout=%q, want %q", out.String(), wantClause)
	}
}

func TestCompletionUsageEnrichmentTokenOnlyOmitsCost(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 4, 15, 13, 0, 0, 0, time.UTC)
	if err := state.RecordUsageLedger(dir, state.UsageLedgerEntry{
		At:              at,
		Target:          "primary",
		TurnID:          "codex-turn-1",
		Input:           int64Ptr(1000),
		CachedInput:     int64Ptr(4000),
		CacheWriteInput: int64Ptr(500),
		Output:          int64Ptr(250),
		ReasoningOutput: int64Ptr(250),
	}); err != nil {
		t.Fatal(err)
	}
	got := enrichCompletionEventWithUsage(report.Event{
		Type: "complete",
		Loop: "example-loop",
		At:   at,
		Text: "example-loop: completion declared; keepgoing has not independently verified success.",
		Data: map[string]any{"basis": "explicit_declaration"},
	}, dir)
	usage, ok := got.Data["usage"].(map[string]any)
	if !ok {
		t.Fatalf("missing usage map: %#v", got.Data)
	}
	if _, hasCost := usage["costUsd"]; hasCost {
		t.Fatalf("costUsd must be omitted when turnsWithCost == 0: %#v", usage)
	}
	if usage["totalTokens"] != int64(6000) || usage["cachedInputTokens"] != int64(4000) || usage["cacheWriteInputTokens"] != int64(500) {
		t.Fatalf("cache tokens not included in totalTokens: %#v", usage)
	}
	if usage["turnsWithTokens"] != 1 || usage["turnsWithCost"] != 0 || usage["turnsWithoutCost"] != 1 || usage["partialCoverage"] != true {
		t.Fatalf("unexpected coverage fields: %#v", usage)
	}
	wantClause := "usage: 6,000 tokens (incl. cache); partial coverage"
	if !strings.HasSuffix(got.Text, " "+wantClause) {
		t.Fatalf("text=%q, want suffix %q", got.Text, wantClause)
	}
	if strings.Contains(got.Text, "cost") || strings.Contains(got.Text, "$") {
		t.Fatalf("unexpected cost in text: %q", got.Text)
	}
}

func TestCompletionUsageEnrichmentPartialTokenCoverage(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC)
	if err := state.RecordUsageLedger(dir, state.UsageLedgerEntry{
		At:      at,
		Target:  "primary",
		TurnID:  "turn-1",
		Input:   int64Ptr(800),
		Output:  int64Ptr(200),
		CostUSD: float64Ptr(0.05),
	}); err != nil {
		t.Fatal(err)
	}
	if err := state.RecordUsageLedger(dir, state.UsageLedgerEntry{
		At:      at.Add(time.Minute),
		Target:  "primary",
		TurnID:  "turn-2",
		CostUSD: float64Ptr(0.02),
	}); err != nil {
		t.Fatal(err)
	}
	got := enrichCompletionEventWithUsage(report.Event{
		Type: "complete",
		Loop: "example-loop",
		At:   at.Add(2 * time.Minute),
		Text: "example-loop: completion declared; keepgoing has not independently verified success.",
		Data: map[string]any{"basis": "explicit_declaration"},
	}, dir)
	usage := got.Data["usage"].(map[string]any)
	if usage["partialCoverage"] != true || usage["turnsWithTokens"] != 1 || usage["turnsWithoutTokens"] != 1 || usage["turnsWithCost"] != 2 || usage["turnsWithoutCost"] != 0 {
		t.Fatalf("unexpected partial token coverage: %#v", usage)
	}
	wantClause := "usage: 1,000 tokens (incl. cache); runner-reported cost $0.0700; partial coverage"
	if !strings.HasSuffix(got.Text, " "+wantClause) {
		t.Fatalf("text=%q, want suffix %q", got.Text, wantClause)
	}
}

func TestCompletionUsageEnrichmentMissingOrCorruptLedgerOmitsUsage(t *testing.T) {
	for _, kind := range []string{"missing", "corrupt", "empty-turns"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			switch kind {
			case "corrupt":
				if err := os.WriteFile(filepath.Join(dir, state.UsageLedgerFileName), []byte("{corrupt"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "empty-turns":
				if err := state.SaveUsageLedger(dir, &state.UsageLedger{
					Version: state.UsageLedgerVersion,
					Since:   time.Date(2026, 4, 15, 0, 0, 0, 0, time.UTC),
					Days:    []state.UsageLedgerDay{},
				}); err != nil {
					t.Fatal(err)
				}
			}
			orig := report.Event{
				Type: "complete",
				Loop: "example-loop",
				Text: "example-loop: completion declared; keepgoing has not independently verified success.",
				Data: map[string]any{"basis": "explicit_declaration"},
			}
			got := enrichCompletionEventWithUsage(orig, dir)
			if _, ok := got.Data["usage"]; ok {
				t.Fatalf("usage should be omitted for %s: %#v", kind, got.Data)
			}
			if got.Text != orig.Text {
				t.Fatalf("text changed for %s: %q", kind, got.Text)
			}
			var out bytes.Buffer
			printCompletionUsage(&out, dir)
			if out.Len() != 0 {
				t.Fatalf("stdout should be empty for %s: %q", kind, out.String())
			}
		})
	}
}

func TestCompletionUsageIgnoresNonCompleteEventsAndForwardsDropped(t *testing.T) {
	dir := t.TempDir()
	if err := state.RecordUsageLedger(dir, state.UsageLedgerEntry{
		At:     time.Date(2026, 4, 15, 15, 0, 0, 0, time.UTC),
		Target: "primary",
		TurnID: "turn-1",
		Input:  int64Ptr(100),
	}); err != nil {
		t.Fatal(err)
	}
	cap := &captureReporter{}
	r := withCompletionUsage(cap, dir)
	ev := report.Event{Type: "await_user", Loop: "example-loop", Text: "needs a person", Data: map[string]any{"note": "hi"}}
	if err := r.Report(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if _, hasUsage := cap.events[0].Data["usage"]; hasUsage {
		t.Fatalf("non-complete event enriched: %#v", cap.events[0])
	}
	if err := r.(report.Dropper).Dropped(ev); err != nil {
		t.Fatal(err)
	}
	if len(cap.dropped) != 1 || cap.dropped[0].Type != "await_user" {
		t.Fatalf("dropped not forwarded: %#v", cap.dropped)
	}
}

func TestCompletionUsageWebhookFormatsAndAwayRedaction(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 4, 15, 16, 0, 0, 0, time.UTC)
	if err := state.RecordUsageLedger(dir, state.UsageLedgerEntry{
		At:          at,
		Target:      "primary",
		TurnID:      "turn-1",
		Input:       int64Ptr(900),
		CachedInput: int64Ptr(100),
		Output:      int64Ptr(50),
		CostUSD:     float64Ptr(0.015),
	}); err != nil {
		t.Fatal(err)
	}
	ev := enrichCompletionEventWithUsage(report.Event{
		Type: "complete",
		Loop: "example-loop",
		At:   at,
		Text: "example-loop: completion declared; keepgoing has not independently verified success.",
		Data: map[string]any{"basis": "explicit_declaration", "verification": "not_recorded"},
	}, dir)

	t.Setenv("EXAMPLE_HOOK_URL", "https://example.com/hook")
	t.Setenv("EXAMPLE_HOOK_SECRET", "whsec_dGVzdHNlY3JldA==")
	for _, format := range []string{"standard", "text", "ntfy"} {
		rc := config.Report{
			Format:    format,
			Scheme:    "standard-webhooks",
			URLEnv:    "EXAMPLE_HOOK_URL",
			SecretEnv: "EXAMPLE_HOOK_SECRET",
			Source:    "example-device",
			Events:    []string{"complete"},
			Timeout:   config.Duration{Duration: time.Second},
		}
		if format == "text" || format == "ntfy" {
			rc.Scheme = "bearer"
		}
		w, err := report.New(rc)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		body, err := w.Body(ev)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		s := string(body)
		switch format {
		case "standard":
			if !strings.Contains(s, `"usage":{`) || !strings.Contains(s, `"totalTokens":1050`) || !strings.Contains(s, `"costUsd":0.015`) {
				t.Fatalf("standard body missing usage: %s", s)
			}
			if !strings.Contains(s, "usage: 1,050 tokens (incl. cache); runner-reported cost $0.0150") {
				t.Fatalf("standard text missing usage clause: %s", s)
			}
		case "text":
			if !strings.Contains(s, "usage: 1,050 tokens (incl. cache); runner-reported cost $0.0150") {
				t.Fatalf("text body missing usage clause: %s", s)
			}
		case "ntfy":
			if strings.Contains(s, "tokens") || strings.Contains(s, "cost") {
				t.Fatalf("ntfy body should remain redacted: %s", s)
			}
		}
	}
	if away := report.AwayText(map[string]any{"level": "quiet", "needs": "complete", "usage": ev.Data["usage"]}); away != "Away mode (Quiet): a loop finished" {
		t.Fatalf("away text leaked usage: %q", away)
	}
}
