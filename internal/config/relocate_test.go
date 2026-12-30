package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestAbsolutePathsReadTheSameFromAnotherFolder(t *testing.T) {
	const loop = `# kept comment
version: 1
loop:
  name: example-loop
  state_dir: state
  prompt: Continue.
  handoff_file: notes/handoff.md
  progress: {repositories: [../example-project, /example/other]}
  probe: {kind: command, command: [./probe.sh, ./kept-argument]}
  network: {command: [bin/online]}
`
	agents := map[string]string{
		"codex":       "  adapter: codex\n  codex: {workdir: ../example-project, cli: ./bin/codex, sandbox: workspace-write}\n",
		"claude":      "  adapter: claude\n  claude: {workdir: ../example-project, cli: ./bin/claude}\n",
		"antigravity": "  adapter: antigravity\n  antigravity: {workdir: ../example-project, cli: ./bin/agy, add_dir: [../example-docs], sandbox: true}\n",
		"process":     "  adapter: process\n  provider: example\n  process: {status_command: [./status.sh], resume_command: [./resume.sh], stop_command: [./stop.sh]}\n",
		"acp":         "  adapter: acp\n  provider: example\n  acp: {workdir: ../example-project, command: [./agent.sh]}\n",
	}
	for name, agent := range agents {
		from, to := t.TempDir(), t.TempDir()
		raw := []byte(loop + agent)
		old := filepath.Join(from, "looptender.yaml")
		if err := os.WriteFile(old, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		before, err := Load(old)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		moved, err := AbsolutePaths(SourceConfig, raw, from, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(moved), "# kept comment") || !strings.Contains(string(moved), "./kept-argument") {
			t.Errorf("%s: %s", name, moved)
		}
		path := filepath.Join(to, "looptender.yaml")
		if err := os.WriteFile(path, moved, 0o600); err != nil {
			t.Fatal(err)
		}
		after, err := Load(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		a, _ := yaml.Marshal(before.Loop)
		b, _ := yaml.Marshal(after.Loop)
		if !bytes.Equal(a, b) {
			t.Errorf("%s reads differently:\n%s\n%s", name, a, b)
		}
	}
}
