package runner

import (
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestCodexAddsLaneFoldersOnTheFirstTurnOnly(t *testing.T) {
	_, set, ok := Resolve(config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: "codex", Sandbox: "workspace-write", Model: "example-model", ExtraArgs: []string{"-c", "model_reasoning_effort=medium"}, AddDirs: []string{"/example/out"}}})
	if !ok {
		t.Fatal("not resolved")
	}
	first := strings.Join(codexArgv(set, ""), " ")
	if first != "codex exec --json -m example-model -s workspace-write --add-dir /example/out -c model_reasoning_effort=medium -" {
		t.Fatalf("first turn %s", first)
	}
	resume := codexArgv(set, "example-session")
	if slices.Contains(resume, "--add-dir") || strings.Join(resume, " ") != `codex exec resume --json -m example-model -c sandbox_mode="workspace-write" -c model_reasoning_effort=medium example-session -` {
		t.Fatalf("resume %v", resume)
	}
	_, plain, _ := Resolve(config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: "codex"}})
	if slices.Contains(codexArgv(plain, ""), "--add-dir") {
		t.Fatal("a route that is not a lane got a folder")
	}
}
