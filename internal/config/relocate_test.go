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
  probe: {kind: command, command: [./probe.sh, ./given.conf, status, missing/file]}
  network: {command: [bin/online]}
`
	agents := map[string]string{
		"codex":       "  adapter: codex\n  codex: {workdir: ../example-project, cli: ./bin/codex, sandbox: workspace-write}\n",
		"claude":      "  adapter: claude\n  claude: {workdir: ../example-project, cli: ./bin/claude}\n",
		"antigravity": "  adapter: antigravity\n  antigravity: {workdir: ../example-project, cli: ./bin/agy, add_dir: [../example-docs], sandbox: true}\n",
		"process":     "  adapter: process\n  provider: example\n  process: {status_command: [./status.sh], resume_command: [./resume.sh, report.sh], stop_command: [./stop.sh]}\n",
		"acp":         "  adapter: acp\n  provider: example\n  acp: {workdir: ../example-project, command: [./agent.sh]}\n",
	}
	for name, agent := range agents {
		from, to := t.TempDir(), t.TempDir()
		raw := []byte(loop + agent)
		old := filepath.Join(from, "looptender.yaml")
		if err := os.WriteFile(old, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{"given.conf", "report.sh"} {
			if err := os.WriteFile(filepath.Join(from, file), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(filepath.Join(from, "status"), 0o700); err != nil {
			t.Fatal(err)
		}
		before, err := Load(old)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		moved, err := AbsolutePaths(SourceConfig, raw, from, from, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(moved), "# kept comment") || !strings.Contains(string(moved), filepath.Join(from, "given.conf")+", status, missing/file]") {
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
		was, _ := before.WithAbsoluteArguments()
		a, _ := yaml.Marshal(was)
		b, _ := yaml.Marshal(after.Loop)
		if !bytes.Equal(a, b) {
			t.Errorf("%s reads differently:\n%s\n%s", name, a, b)
		}
	}
}

func TestAbsolutePathsRefusesARelativePathInsideALongerArgument(t *testing.T) {
	from := t.TempDir()
	if err := os.WriteFile(filepath.Join(from, "busy.sh"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for command, refused := range map[string]bool{
		`[sh, busy.sh]`:                false,
		`[sh, -c, "exec ./busy.sh"]`:   true,
		`[example, --file=./busy.sh]`:  true,
		`[sh, -c, "cd /x && ./run"]`:   false,
		`[example, --verbose, status]`: false,
	} {
		raw := []byte("version: 1\nloop:\n  yield: {busy_command: " + command + "}\n")
		moved, err := AbsolutePaths(SourceConfig, raw, from, from, nil)
		if (err != nil) != refused || refused && !strings.Contains(err.Error(), "loop.yield.busy_command") {
			t.Errorf("%s: %v %s", command, err, moved)
		}
	}
}
