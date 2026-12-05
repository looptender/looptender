package handoff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
)

// Acceptance 2, handoff side: a generated brief and a written handoff file
// each carry the feedback records instruction exactly once, with and
// without prompt_goal; a loop that names no file gets none.
func TestComposeBriefCarriesFeedbackRecordsOnce(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "loop-state")
	private := filepath.Join(root, "private")
	if err := os.MkdirAll(private, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(private, "feedback.md")
	if err := os.WriteFile(file, []byte("PRIVATE_FEEDBACK_NEVER_OPENED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	handoffFile := filepath.Join(private, "handoff.md")
	if err := os.WriteFile(handoffFile, []byte("Fictional handoff notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := control.GoalSpec{Title: "Fictional goal", ObjectiveRefs: []string{"o.md"}, AcceptanceRefs: []string{"a.md"}}
	if _, err := control.WriteGoal(stateDir, "example-loop", "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	facts := Facts{Loop: "example-loop", At: time.Now().UTC(), From: "primary", To: "fallback", Reason: "rate_limit"}
	compose := func(promptGoal bool, handoffPath string) string {
		t.Helper()
		loop := config.Loop{Name: "example-loop", StateDir: stateDir, Prompt: "Keep going.", PromptGoal: promptGoal, HandoffFile: handoffPath}
		m, err := ComposeBrief(loop, facts)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(m.Text, "PRIVATE_FEEDBACK_NEVER_OPENED") {
			t.Fatal("the brief carried the file's content")
		}
		return m.Text
	}
	cases := []struct {
		promptGoal bool
		handoff    string
	}{{false, ""}, {true, ""}, {false, handoffFile}, {true, handoffFile}}
	for _, c := range cases {
		if text := compose(c.promptGoal, c.handoff); strings.Contains(text, prompt.FeedbackRecordsInstruction) || strings.Contains(text, "Feedback records") {
			t.Fatalf("unnamed, prompt_goal=%v handoff=%q: %s", c.promptGoal, c.handoff, text)
		}
	}
	now := time.Now().UTC()
	if err := control.SaveFeedbackRecords(stateDir, control.DecisionsRecord{Path: file, By: "person", NamedAt: now, Baseline: control.DecisionsRecordStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		text := compose(c.promptGoal, c.handoff)
		if n := strings.Count(text, prompt.FeedbackRecordsInstruction); n != 1 {
			t.Fatalf("named, prompt_goal=%v handoff=%q: instruction %d times:\n%s", c.promptGoal, c.handoff, n, text)
		}
		if !strings.Contains(text, file) {
			t.Fatalf("named, prompt_goal=%v handoff=%q: no path:\n%s", c.promptGoal, c.handoff, text)
		}
	}
}
