//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/schedule"
)

func scheduledArgv(t *testing.T, provider, effort string) []string {
	t.Helper()
	realRoutes, realExecutor := scheduleRoutes, scheduleExecutor
	c := newScheduleCLI(t)
	scheduleRoutes, scheduleExecutor = realRoutes, realExecutor
	routes := filepath.Join(t.TempDir(), "routes.yaml")
	setting := ""
	if effort != "" {
		setting = "effort: " + effort + ", "
	}
	write(t, routes, "version: 1\nroutes:\n  - {id: example-route, provider: "+provider+", model: example-model, "+setting+"group: example-a, enter: headless}\n", 0o600)
	t.Setenv("LOOPTENDER_ROUTES_FILE", routes)
	t.Setenv("KEEPGOING_ROUTES_FILE", "")
	bin := t.TempDir()
	record := filepath.Join(bin, "argv")
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' \"$@\" > '" + record + "'\n"
	write(t, filepath.Join(bin, "claude"), script+`echo '{"type":"result","subtype":"success","is_error":false,"session_id":"example-session"}'`+"\n", 0o700)
	write(t, filepath.Join(bin, "codex"), script+`echo '{"type":"thread.started","thread_id":"example-session"}'`+"\n"+`echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}'`+"\n", 0o700)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var added struct {
		Schedule schedule.Schedule `json:"schedule"`
	}
	out := c.run(exitOK, "add", "--name", "Example digest", "--route", "example-route", "--prompt-file", c.prompt, "--workdir", t.TempDir(), "--every", "6h", "--json")
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatal(err)
	}
	c.run(exitOK, "run-now", added.Schedule.ID, "--revision", added.Schedule.Revision, "--key", "example-1")
	if out := c.run(exitOK, "tick"); !strings.Contains(out, schedule.StateSucceeded) {
		t.Fatalf("tick: %s", out)
	}
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func TestScheduledSessionRunsAtItsRoutesModelAndEffort(t *testing.T) {
	for _, tc := range []struct {
		name, provider, effort string
		want                   []string
	}{
		{"codex with an effort", "codex", "high", []string{"exec", "--json", "-m", "example-model", "-c", `model_reasoning_effort="high"`, "-"}},
		{"codex without an effort", "codex", "", []string{"exec", "--json", "-m", "example-model", "-"}},
		{"claude code with an effort", "claude-code", "high", []string{"-p", "--output-format", "json", "--model", "example-model", "--effort", "high"}},
		{"claude code without an effort", "claude-code", "", []string{"-p", "--output-format", "json", "--model", "example-model"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := scheduledArgv(t, tc.provider, tc.effort); !slices.Equal(got, tc.want) {
				t.Errorf("argv %q, want %q", got, tc.want)
			}
		})
	}
}

func TestScheduledCodexEffortMatchesALoops(t *testing.T) {
	f := newSetupFixture(t)
	if code, _, stderr := f.run(t, coordinatorArgs(f, "codex", "--toolchain", "none", "--model", "example-model", "--effort", "medium"), ""); code != exitOK {
		t.Fatalf("init: %d %s", code, stderr)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	loop := cfg.Loop.Agent.Codex.ExtraArgs
	if len(loop) != 2 || cfg.Loop.Agent.Effort() != "medium" {
		t.Fatalf("loop arguments %q", loop)
	}
	got := scheduledArgv(t, "codex", "medium")
	if at := slices.Index(got, loop[0]); at < 0 || at+1 >= len(got) || got[at+1] != loop[1] {
		t.Errorf("scheduled argv %q lacks the loop's effort arguments %q", got, loop)
	}
}
