package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	for _, s := range []string{out.String(), limitsStepLanes(cfg.Loop, step, limitsKindHeadless, "claude-code", 0, 0).Text} {
		if strings.Contains(s, lanesNotToOtherProviders) || !strings.Contains(s, "same agent and login") || !strings.Contains(s, "usage updates on in Accounts") {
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

func TestNativeLaneUnknownMoveVisibleWithMovesOff(t *testing.T) {
	cfg, err := config.Load(registryConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	cfg.FallbackSet = nil
	dir := cfg.Loop.StateDir
	if err := nativelane.Enable(dir, 1, 2, "claude-code"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	l := nativelane.Lane{ID: "docs", Backend: nativelane.BackendHeadless, Adapter: "claude", SessionHome: nativelane.SessionHomeDefault, SessionID: "00000000-0000-4000-8000-000000000001", SpawnedAt: now.Add(-time.Hour), Route: "second", State: nativelane.Unknown, MoveSettings: strings.Repeat("a", 64), MoveLogin: strings.Repeat("b", 64), Moves: []nativelane.Move{{From: "first", To: "second", FromModel: "large", ToModel: "small", Turn: now.Add(-time.Minute), At: now, Effort: "medium"}}}
	f := nativelane.File{Version: nativelane.VersionWithMoves, Lanes: []nativelane.Lane{l}}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, nativelane.RecordFile), b, 0600); err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	writeNativeMoveStatus(&text, cfg)
	if !strings.Contains(text.String(), "docs") || !strings.Contains(text.String(), "start unknown, held without retry") {
		t.Error(text.String())
	}
	out, err := readStatus(t.Context(), cfg, now, time.Minute, noDaemon)
	if err != nil {
		t.Fatal(err)
	}
	b, err = json.Marshal(out)
	if err != nil || !bytes.Contains(b, []byte(`"unknownNativeLaneStarts":["docs"]`)) {
		t.Error("missing unknown start from JSON", err)
	}
}

func TestNativeLaneStatusExplainsEndpointHold(t *testing.T) {
	cfg := &config.Config{}
	cfg.Loop.Agent = config.Agent{Adapter: "codex", Codex: &config.Codex{Env: map[string]string{"OPENAI_BASE_URL": "https://example.com"}}}
	var out bytes.Buffer
	writeNativeMoves(&out, cfg, nativelane.Lane{ID: "docs", Adapter: "codex", Route: "primary"})
	if !strings.Contains(out.String(), "endpoint") || strings.Contains(out.String(), "example.com") {
		t.Fatal(out.String())
	}
}

func TestClaudeLaneStatusShowsRetryAndFinalHold(t *testing.T) {
	cfg := &config.Config{}
	l := nativelane.Lane{ID: "docs", Route: "primary", Limit: &nativelane.Limit{Scope: nativelane.ScopeRetry}}
	var out bytes.Buffer
	writeNativeMoves(&out, cfg, l)
	if !strings.Contains(out.String(), "one check left") {
		t.Fatal(out.String())
	}
	l.Limit.Final = true
	out.Reset()
	writeNativeMoves(&out, cfg, l)
	if !strings.Contains(out.String(), "held at a Claude limit") || strings.Contains(out.String(), "one check left") {
		t.Fatal(out.String())
	}
}

func TestNativeProviderMoveStatusKeepsBothProviders(t *testing.T) {
	l := nativelane.Lane{ID: "docs", Adapter: "codex", Moves: []nativelane.Move{{Provider: &nativelane.ProviderChange{FromAdapter: "claude"}, FromModel: "example-first", ToModel: "example-next"}}}
	for _, want := range []string{"start unknown, held without retry", "new session", "held at another limit"} {
		var out bytes.Buffer
		writeNativeMoves(&out, &config.Config{}, l)
		if !strings.Contains(out.String(), "claude example-first to codex example-next") || !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
		if l.Moves[0].Started {
			l.Limit = &nativelane.Limit{Final: true}
		}
		l.Moves[0].Started = true
	}
}
