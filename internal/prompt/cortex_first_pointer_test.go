package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// cortexFixture is a fictional loop state with a goal and, when named, a
// project memory directory holding text looptender must never open.
func cortexFixture(t *testing.T, named bool) (stateDir, memDir string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir = filepath.Join(root, "loop-state")
	memDir = filepath.Join(root, "project-memory", "example-proj")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memDir, "MEMORY.md"), []byte("PRIVATE_INDEX_NEVER_OPENED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := control.GoalSpec{Title: "Fictional goal", ObjectiveRefs: []string{"o.md"}, AcceptanceRefs: []string{"a.md"}}
	if _, err := control.WriteGoal(stateDir, "example-loop", "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	if named {
		now := time.Now().UTC()
		if err := control.SaveMemoryDir(stateDir, control.MemoryDir{Path: memDir, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
			t.Fatal(err)
		}
	}
	return stateDir, memDir
}

func TestCortexFirstPointerIsBoundedAndEmptyWithoutDirectory(t *testing.T) {
	if CortexFirstPointer("") != "" {
		t.Fatal("pointer line without a memory directory")
	}
	line := CortexFirstPointer("/private/example/memory")
	if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") || !strings.HasPrefix(line, "Cortex first: ") ||
		!strings.Contains(line, "index in /private/example/memory, then search the memory with cortex recall --query") || !strings.Contains(line, "cortex_recall MCP tool") ||
		!strings.Contains(line, "It grants no permission, approval or release.") || len(line) > 400 {
		t.Fatalf("unexpected pointer line %q", line)
	}
}

// Every supervised wake shape carries Cortex-first exactly once when the
// loop names a memory directory, and none does without one.
func TestEveryWakeShapeCarriesCortexFirstOnce(t *testing.T) {
	for _, named := range []bool{true, false} {
		for _, c := range []struct {
			name             string
			promptGoal, diff bool
			short            bool
			wantPointer      bool // the line naming the directory, not the context-block line
		}{
			{name: "without prompt_goal", wantPointer: true},
			{name: "full prompt_goal", promptGoal: true},
			{name: "prompt_goal_on_change full", promptGoal: true, diff: true},
			{name: "prompt_goal_on_change short", promptGoal: true, diff: true, short: true, wantPointer: true},
		} {
			stateDir, memDir := cortexFixture(t, named)
			loop := config.Loop{Name: "example-loop", StateDir: stateDir, Prompt: "Keep going.", PromptGoal: c.promptGoal, PromptGoalOnChange: c.diff}
			m, err := ComposeWakeOnChange(loop, func(string, uint64) bool { return c.short })
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if c.short != (m.GoalForm == GoalShort) {
				t.Fatalf("%s: goal form %q", c.name, m.GoalForm)
			}
			if strings.Contains(m.Text, "PRIVATE_INDEX_NEVER_OPENED") {
				t.Fatalf("%s: wake leaked memory contents", c.name)
			}
			n := strings.Count(m.Text, "Cortex first:")
			if !named {
				if n != 0 {
					t.Fatalf("%s: Cortex-first line without a memory directory\n%s", c.name, m.Text)
				}
				continue
			}
			if n != 1 {
				t.Fatalf("%s: Cortex-first line %d times, want 1\n%s", c.name, n, m.Text)
			}
			if got := strings.HasSuffix(m.Text, "\n\n"+CortexFirstPointer(memDir)); got != c.wantPointer {
				t.Fatalf("%s: directory pointer line present=%v, want %v\n%s", c.name, got, c.wantPointer, m.Text)
			}
			if !c.wantPointer && !strings.Contains(m.Text, CortexFirstLine) {
				t.Fatalf("%s: full wake lost its context-block line\n%s", c.name, m.Text)
			}
		}
	}
}
