package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestDoctorNamesModelsThatShareALimitGroup(t *testing.T) {
	step := func(id, group, model string) config.Candidate {
		return config.Candidate{ID: id, Agent: config.Agent{Adapter: "claude", Provider: "claude-code", Group: group, Claude: &config.Claude{Model: model}}}
	}
	cfg := &config.Config{FallbackSet: &config.Fallbacks{}}
	cfg.Loop.Agent = step("", "example-large", "example-large").Agent
	cfg.FallbackSet.Candidates = []config.Candidate{step("medium", "claude-code", "example-medium"), step("small", "claude-code", "example-small"), step("other", "example-other", "example-small")}
	if w := sharedLimitWarning(cfg); !strings.Contains(w, "medium and small (claude-code)") || strings.Contains(w, "small and other") || strings.Contains(w, "primary") {
		t.Fatalf("%q", w)
	}
	cfg.FallbackSet.Candidates[1].Disabled = true
	if w := sharedLimitWarning(cfg); w != "" {
		t.Fatalf("%q", w)
	}
}
