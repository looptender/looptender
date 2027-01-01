package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestGrokAuthenticateWarnsOnlyWhereItIsOn(t *testing.T) {
	agent := func(on bool) config.Agent {
		return config.Agent{Adapter: "cursor", Cursor: &config.Cursor{Transport: config.CursorTransportACP, Authenticate: on}}
	}
	cfg := &config.Config{Loop: config.Loop{Agent: agent(false)}, FallbackSet: &config.Fallbacks{Candidates: []config.Candidate{{ID: "example-off", Agent: agent(false)}, {ID: "example-on", Agent: agent(true)}}}}
	if got := grokAuthenticateWarnings(cfg); len(got) != 1 || !strings.Contains(got[0], "no effect") || !strings.Contains(got[0], "route example-on") {
		t.Fatalf("%q", got)
	}
	cfg.Loop.Agent = agent(true)
	if got := grokAuthenticateWarnings(cfg); len(got) != 2 || !strings.Contains(got[0], "this loop") {
		t.Fatalf("%q", got)
	}
}
