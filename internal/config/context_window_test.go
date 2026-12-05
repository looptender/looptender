package config

import (
	"strings"
	"testing"
)

// The context-threshold reset has no default: a loop without the key has
// none, and a set key is read as written.
func TestContextWindowOffByDefault(t *testing.T) {
	cfg, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.ContextWindowResetAt() != nil {
		t.Fatal("a threshold is set without being configured")
	}
	cfg, err = Parse([]byte(valid + "  context_window:\n    reset_at: 0.8\n"))
	if err != nil {
		t.Fatal(err)
	}
	if v := cfg.Loop.ContextWindowResetAt(); v == nil || *v != 0.8 {
		t.Fatalf("reset_at = %v", v)
	}
}

// It refuses an out-of-range value, an empty block, and a loop whose agent
// reports no reading, naming the rule.
func TestContextWindowRejects(t *testing.T) {
	headless := strings.Replace(strings.Replace(valid, "adapter: bb", "adapter: claude", 1), "  bb:\n    thread: thr_example123\n", "  claude: {workdir: /fictional/example-app, model: sonnet}\n", 1)
	for name, c := range map[string]struct{ yaml, want string }{
		"empty block":   {valid + "  context_window: {}\n", "loop.context_window needs reset_at or propose_handoff_at_tokens"},
		"too low":       {valid + "  context_window:\n    reset_at: 0.4\n", "must be between 0.50 and 0.95"},
		"too high":      {valid + "  context_window:\n    reset_at: 0.96\n", "must be between 0.50 and 0.95"},
		"a percentage":  {valid + "  context_window:\n    reset_at: 80\n", "must be between 0.50 and 0.95"},
		"not a number":  {valid + "  context_window:\n    reset_at: .nan\n", "must be between 0.50 and 0.95"},
		"unknown field": {valid + "  context_window:\n    reset_at: 0.8\n    compact: true\n", "compact"},
		"not BB":        {headless + "  context_window:\n    reset_at: 0.8\n", "needs a loop on a BB thread (rule: context_window_reading)"},
	} {
		_, err := Parse([]byte(c.yaml))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, v := range []string{"0.5", "0.95"} {
		if _, err := Parse([]byte(valid + "  context_window:\n    reset_at: " + v + "\n")); err != nil {
			t.Errorf("reset_at %s: %v", v, err)
		}
	}
}

// propose_handoff_at_tokens is off by default, may be set alone, and is read
// as written.
func TestContextWindowProposeAtOffByDefault(t *testing.T) {
	cfg, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.ContextWindowProposeAt() != nil {
		t.Fatal("a handoff threshold is set without being configured")
	}
	cfg, err = Parse([]byte(valid + "  context_window:\n    propose_handoff_at_tokens: 350000\n"))
	if err != nil {
		t.Fatal(err)
	}
	if v := cfg.Loop.ContextWindowProposeAt(); v == nil || *v != 350_000 {
		t.Fatalf("propose_handoff_at_tokens = %v", v)
	}
	if cfg.Loop.ContextWindowResetAt() != nil {
		t.Fatal("setting the handoff threshold set reset_at")
	}
	cfg, err = Parse([]byte(valid + "  context_window:\n    reset_at: 0.8\n    propose_handoff_at_tokens: 350000\n"))
	if err != nil || cfg.Loop.ContextWindowProposeAt() == nil || cfg.Loop.ContextWindowResetAt() == nil {
		t.Fatalf("both keys: %v", err)
	}
}

// It refuses a value out of bounds or not a whole number, and a loop whose
// agent reports no reading, naming the rule.
func TestContextWindowProposeAtRejects(t *testing.T) {
	codex := strings.Replace(strings.Replace(valid, "adapter: bb", "adapter: codex", 1), "  bb:\n    thread: thr_example123\n", "  codex: {workdir: /fictional/example-app}\n", 1)
	for name, c := range map[string]struct{ yaml, want string }{
		"too low":    {valid + "  context_window:\n    propose_handoff_at_tokens: 19999\n", "must be a whole number of tokens from 20000 to 100000000"},
		"too high":   {valid + "  context_window:\n    propose_handoff_at_tokens: 100000001\n", "must be a whole number of tokens from 20000 to 100000000"},
		"negative":   {valid + "  context_window:\n    propose_handoff_at_tokens: -350000\n", "must be a whole number of tokens"},
		"a fraction": {valid + "  context_window:\n    propose_handoff_at_tokens: 350000.5\n", `"350000.5" is not a whole number of tokens`},
		"a share":    {valid + "  context_window:\n    propose_handoff_at_tokens: 0.35\n", `"0.35" is not a whole number of tokens`},
		"quoted":     {valid + "  context_window:\n    propose_handoff_at_tokens: \"350000\"\n", `"350000" is not a whole number of tokens`},
		"codex loop": {codex + "  context_window:\n    propose_handoff_at_tokens: 350000\n", "needs a loop on a BB thread (rule: context_window_reading)"},
	} {
		_, err := Parse([]byte(c.yaml))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, v := range []string{"20000", "100000000"} {
		if _, err := Parse([]byte(valid + "  context_window:\n    propose_handoff_at_tokens: " + v + "\n")); err != nil {
			t.Errorf("propose_handoff_at_tokens %s: %v", v, err)
		}
	}
}
