package runner

import (
	"slices"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestCodexLoopPassesItsRouteEffortOnce(t *testing.T) {
	l := config.Loop{Agent: config.Agent{Adapter: "codex", Provider: "codex", Group: "example-first",
		Codex: &config.Codex{CLI: "codex", Workdir: "/private/example/app", Model: "example-small", ExtraArgs: []string{"--search", "-c", `model_reasoning_effort="low"`}}}}
	list := config.Routes{Version: 1, Routes: []config.Route{{ID: "example-route", Provider: "codex", Model: "example-model", Effort: "high", Group: "example-second", Enter: config.EnterHeadless}}}
	fb, skipped := list.Resolve(l)
	if fb == nil {
		t.Fatalf("left out: %+v", skipped)
	}
	spec, set, ok := Resolve(fb.Candidates[0].Agent)
	if !ok {
		t.Fatal("no runner settings")
	}
	effort := config.CodexEffortArgs("high")
	for session, want := range map[string][]string{
		"":                {"codex", "exec", "--json", "-m", "example-model", effort[0], effort[1], "--search", "-"},
		"example-session": {"codex", "exec", "resume", "--json", "-m", "example-model", effort[0], effort[1], "--search", "example-session", "-"},
	} {
		if got := spec.Argv(set, session, ""); !slices.Equal(got, want) {
			t.Errorf("argv %q, want %q", got, want)
		}
	}
}
