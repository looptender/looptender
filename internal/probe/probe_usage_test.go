package probe

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func TestExtractProbeUsageClaudeAndCodex(t *testing.T) {
	claudeRaw := []byte(`{"type":"system","subtype":"init"}
{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.0042,"usage":{"input_tokens":120,"cache_read_input_tokens":40,"cache_creation_input_tokens":10,"output_tokens":5}}
`)
	tokens, cost := extractProbeUsage(nil, "claude", claudeRaw)
	if tokens == nil {
		t.Fatalf("expected claude tokens, got nil")
	}
	if tokens.Input == nil || *tokens.Input != 120 ||
		tokens.CachedInput == nil || *tokens.CachedInput != 40 ||
		tokens.CacheWriteInput == nil || *tokens.CacheWriteInput != 10 ||
		tokens.Output == nil || *tokens.Output != 5 ||
		tokens.ReasoningOutput != nil ||
		tokens.CostUSD != nil {
		t.Fatalf("unexpected claude tokens: %+v", tokens)
	}
	if cost == nil || *cost != 0.0042 {
		t.Fatalf("expected claude cost 0.0042, got %v", cost)
	}

	claudeCostOnly := []byte(`{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.0015}`)
	tokens, cost = extractProbeUsage(nil, "claude", claudeCostOnly)
	if tokens != nil {
		t.Fatalf("expected nil tokens when claude omits usage, got %+v", tokens)
	}
	if cost == nil || *cost != 0.0015 {
		t.Fatalf("expected claude cost 0.0015, got %v", cost)
	}

	claudeNegCost := []byte(`{"type":"result","subtype":"success","is_error":false,"total_cost_usd":-1.5,"usage":{"input_tokens":10,"output_tokens":2}}`)
	tokens, cost = extractProbeUsage(nil, "claude", claudeNegCost)
	if tokens == nil || tokens.Input == nil || *tokens.Input != 10 {
		t.Fatalf("expected valid claude tokens despite negative cost, got %+v", tokens)
	}
	if cost != nil {
		t.Fatalf("expected negative cost to be dropped, got %v", *cost)
	}

	codexRaw := []byte(`{"type":"thread.started","thread_id":"thr_example"}
{"type":"turn.completed","usage":{"input_tokens":200,"cached_input_tokens":50,"output_tokens":15,"reasoning_output_tokens":4}}
`)
	tokens, cost = extractProbeUsage(nil, "codex", codexRaw)
	if tokens == nil {
		t.Fatalf("expected codex tokens, got nil")
	}
	if tokens.Input == nil || *tokens.Input != 200 ||
		tokens.CachedInput == nil || *tokens.CachedInput != 50 ||
		tokens.Output == nil || *tokens.Output != 15 ||
		tokens.ReasoningOutput == nil || *tokens.ReasoningOutput != 4 {
		t.Fatalf("unexpected codex tokens: %+v", tokens)
	}
	if cost != nil {
		t.Fatalf("codex probe must never fabricate CostUSD, got %v", *cost)
	}

	for _, kind := range []string{KindACP, KindAntigravity, KindGrok, "command", "custom", "process"} {
		tokens, cost = extractProbeUsage(nil, kind, claudeRaw)
		if tokens != nil || cost != nil {
			t.Fatalf("kind %q should leave tokens and cost nil, got tokens=%+v cost=%v", kind, tokens, cost)
		}
	}
}

func TestRunPopulatesStructuredProbeUsage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	claudeCLI := filepath.Join(dir, "fake-claude")
	claudeScript := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"OK\",\"total_cost_usd\":0.0025,\"usage\":{\"input_tokens\":50,\"output_tokens\":3}}'\n"
	if err := os.WriteFile(claudeCLI, []byte(claudeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	cClaude := config.Candidate{
		ID:    "claude-example",
		Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: claudeCLI}},
		Probe: config.Probe{Kind: "claude"},
	}
	res := Run(context.Background(), cClaude, Scheduled, 5*time.Second)
	if !res.OK {
		t.Fatalf("expected claude probe OK, got %+v", res)
	}
	if res.Tokens == nil || res.Tokens.Input == nil || *res.Tokens.Input != 50 || res.Tokens.Output == nil || *res.Tokens.Output != 3 {
		t.Fatalf("expected structured claude probe tokens, got %+v", res.Tokens)
	}
	if res.CostUSD == nil || *res.CostUSD != 0.0025 {
		t.Fatalf("expected structured claude probe cost 0.0025, got %v", res.CostUSD)
	}

	codexCLI := filepath.Join(dir, "fake-codex")
	codexScript := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":80,\"cached_input_tokens\":20,\"output_tokens\":4}}'\n"
	if err := os.WriteFile(codexCLI, []byte(codexScript), 0o700); err != nil {
		t.Fatal(err)
	}
	cCodex := config.Candidate{
		ID:    "codex-example",
		Agent: config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: codexCLI}},
		Probe: config.Probe{Kind: "codex"},
	}
	res = Run(context.Background(), cCodex, Exact, 5*time.Second)
	if !res.OK {
		t.Fatalf("expected codex probe OK, got %+v", res)
	}
	if res.Tokens == nil || res.Tokens.Input == nil || *res.Tokens.Input != 80 || res.Tokens.CachedInput == nil || *res.Tokens.CachedInput != 20 || res.Tokens.Output == nil || *res.Tokens.Output != 4 {
		t.Fatalf("expected structured codex probe tokens, got %+v", res.Tokens)
	}
	if res.CostUSD != nil {
		t.Fatalf("expected nil CostUSD for codex probe, got %v", *res.CostUSD)
	}
}
