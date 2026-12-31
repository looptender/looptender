package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestNativeMoveReviewAndChangedSettings(t *testing.T) {
	cfg := &config.Config{}
	cfg.Loop.StateDir = t.TempDir()
	cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	cfg.Loop.Agent = config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "example"}}
	step := config.Candidate{ID: "next", Lanes: config.LanesSame, Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "other"}}}
	cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{step}}
	var out bytes.Buffer
	lanesWriteReview(&out, cfg, "claude-code", true, nil, 1, 2, nativelane.GitOptions{})
	for _, s := range []string{out.String(), limitsStepLanes(step, limitsKindHeadless, "claude-code", 0, 0, cfg.Loop.Errors.FailoverOn...).Text} {
		if !strings.Contains(s, lanesNotToOtherProviders) || !strings.Contains(s, "same agent and login") {
			t.Fatal(s)
		}
	}
	out.Reset()
	writeNativeMoves(&out, cfg, nativelane.Lane{ID: "docs", Route: "primary", MoveSettings: strings.Repeat("0", 64), Limit: &nativelane.Limit{}})
	if !strings.Contains(out.String(), "saved route settings no longer match") {
		t.Fatal(out.String())
	}
}

func TestNativeLaneReviewNamesCapsAndDisabledFailover(t *testing.T) {
	cfg := &config.Config{FallbackSet: &config.Fallbacks{Candidates: []config.Candidate{{ID: "next", Lanes: config.LanesSame, Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "small"}}}}}}
	cfg.Loop.Errors.FailoverOn = []string{"network"}
	if s := nativeLimitReview(cfg); !strings.Contains(s, "rate_limit") || !strings.Contains(s, "off") {
		t.Error(s)
	}
	cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	if s := nativeLimitReview(cfg); !strings.Contains(s, "five") || !strings.Contains(s, "once per lane") {
		t.Error(s)
	}
}
