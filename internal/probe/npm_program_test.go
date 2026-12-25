package probe

import (
	"context"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testnpm"
)

func TestProbesReachAnNpmProgram(t *testing.T) {
	for name, c := range map[string]struct {
		candidate func(cli string) config.Candidate
		want      []string
	}{
		"claude": {func(cli string) config.Candidate {
			return config.Candidate{ID: "example", Probe: config.Probe{Kind: "claude", CLI: cli}}
		}, []string{"-p", Prompt, "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--restricted", "--strict-mcp-config", "--tools", "", "--max-turns", "1"}},
		"command": {func(cli string) config.Candidate {
			return config.Candidate{ID: "example", Probe: config.Probe{Kind: "command", Command: []string{cli, `one "two" & three`}}}
		}, []string{`one "two" & three`}},
		"grok": {func(cli string) config.Candidate {
			return config.Candidate{ID: "example", Probe: config.Probe{Kind: KindGrok}, Agent: config.Agent{Adapter: "cursor", Provider: "cursor", Cursor: &config.Cursor{Transport: config.CursorTransportACP, CLI: cli, Model: "example-model"}}}
		}, []string{"agent", "--no-leader", "stdio"}},
		"acp": {func(cli string) config.Candidate {
			return config.Candidate{ID: "example", Probe: config.Probe{Kind: KindACP}, Agent: config.Agent{Adapter: "acp", Provider: "acp", ACP: &config.ACPConfig{Command: []string{cli, "one & two"}}}}
		}, []string{"one & two"}},
	} {
		t.Run(name, func(t *testing.T) {
			program := testnpm.Install(t, filepath.Join(t.TempDir(), "Example Person", "npm"), "agent", "", false)
			Run(context.Background(), c.candidate(program.Path), Scheduled, 20*time.Second)
			if calls := program.Calls(t); len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, c.want) {
				t.Errorf("calls %q, want %q", calls, c.want)
			}
		})
	}
}

func TestAnUnsafeProbeIsNotRunForAnNpmProgram(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only cmd.exe cannot take a line break")
	}
	program := testnpm.Install(t, filepath.Join(t.TempDir(), "npm"), "agent", "", false)
	r := Run(context.Background(), config.Candidate{ID: "example", Probe: config.Probe{Kind: "command", Command: []string{program.Path, "one\ntwo"}}}, Scheduled, 20*time.Second)
	if r.OK || r.ErrorClass != "unknown" || !strings.Contains(r.Detail, "line break") || len(program.Calls(t)) != 0 {
		t.Errorf("%+v, calls %q, want a refusal that says why", r, program.Calls(t))
	}
}
