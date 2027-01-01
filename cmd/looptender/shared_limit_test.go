package main

import (
	"bytes"
	"context"
	"os"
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

func TestValidateAndStatusNameASharedLimit(t *testing.T) {
	f := newAddFixture(t)
	if code, _, errOut := f.add(t, "", "--non-interactive", "--agent", "codex", "--model", "example-small", "--group", "example-small", "--id", "small"); code != exitOK {
		t.Fatalf("%d: %s", code, errOut)
	}
	output := func(command string) string {
		var out, errOut bytes.Buffer
		run(context.Background(), []string{command, "-c", f.cfg}, &out, &errOut)
		return out.String() + errOut.String()
	}
	const shared = "the loop never moves to the other: primary and small (codex)."
	for _, command := range []string{"validate", "status"} {
		if got := output(command); strings.Contains(got, shared) {
			t.Fatalf("%s names a shared limit for separate groups:\n%s", command, got)
		}
	}
	raw, err := os.ReadFile(f.fallbacks)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.fallbacks, []byte(strings.Replace(string(raw), "group: example-small", "group: codex", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"validate", "status"} {
		if got := output(command); !strings.Contains(got, shared) {
			t.Fatalf("%s does not name the shared limit:\n%s", command, got)
		}
	}
}
