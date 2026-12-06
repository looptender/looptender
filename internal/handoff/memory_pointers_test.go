package handoff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestComposeBriefIncludesMemoryPointersWithoutPromptGoal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "loop-state")
	memDir := filepath.Join(root, "project-memory", "example-proj")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	workFile := filepath.Join(memDir, "WORK.md")
	decFile := filepath.Join(memDir, "decisions.md")
	for _, p := range []string{workFile, decFile} {
		if err := os.WriteFile(p, []byte("PRIVATE_PROSE_NEVER_OPENED\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	if err := control.SaveMemoryDir(stateDir, control.MemoryDir{Path: memDir, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveDecisionsRecord(stateDir, control.DecisionsRecord{Path: decFile, By: "person", NamedAt: now, Baseline: control.DecisionsRecordStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}

	loop := config.Loop{
		Name:       "example-loop",
		StateDir:   stateDir,
		Prompt:     "Keep going.",
		PromptGoal: false,
		Memory:     &config.Memory{Version: 1, WorkFile: workFile, WorkID: "example_work"},
	}
	msg, err := ComposeBrief(loop, Facts{Loop: "example-loop", At: now, From: "primary", To: "fallback", Reason: "rate_limit"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Project memory directory: " + memDir,
		"Decisions record: " + decFile,
		"Work file (example_work): " + workFile,
		"Cortex first: before searching conversation history",
	} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("ComposeBrief missing %q\nfull:\n%s", want, msg.Text)
		}
	}
	if strings.Contains(msg.Text, "PRIVATE_PROSE_NEVER_OPENED") {
		t.Fatal("ComposeBrief leaked file contents")
	}
	// The wake's own Cortex-first pointer goes only with supervised wakes:
	// a brief carries the line once, after its pointer lines.
	if n := strings.Count(msg.Text, "Cortex first:"); n != 1 {
		t.Fatalf("brief carries the Cortex-first line %d times, want 1\n%s", n, msg.Text)
	}
}
