package prompt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// feedbackFixture is a loop with a goal and prompt_goal, and a private
// feedback records file it may name. The file's content must never reach a
// wake.
func feedbackFixture(t *testing.T) (config.Loop, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "loop-state")
	private := filepath.Join(root, "private-feedback")
	if err := os.MkdirAll(private, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(private, "fictional-feedback.md")
	if err := os.WriteFile(file, []byte("SECRET_FEEDBACK_NEVER_READ\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := control.GoalSpec{Title: "Fictional goal", ObjectiveRefs: []string{"o.md"}, AcceptanceRefs: []string{"a.md"}}
	if _, err := control.WriteGoal(stateDir, "example-loop", "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	return config.Loop{Name: "example-loop", StateDir: stateDir, PromptGoal: true}, file, root
}

func nameFeedbackRecords(t *testing.T, stateDir, path string) {
	t.Helper()
	now := time.Now().UTC()
	if err := control.SaveFeedbackRecords(stateDir, control.DecisionsRecord{Path: path, By: "person", NamedAt: now, Baseline: control.DecisionsRecordStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
}

// unsetGoalWake is the full wake exactly as main composed it before the
// feedback records file existed: the fixed preamble and the context object.
func unsetGoalWake(t *testing.T, loop config.Loop) string {
	t.Helper()
	g, err := control.LoadGoal(loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	current := g.Revisions[len(g.Revisions)-1]
	b, err := json.MarshalIndent(struct {
		ID       string           `json:"id"`
		Revision uint64           `json:"revision"`
		Spec     control.GoalSpec `json:"spec"`
	}{g.ID, current.Revision, current.Spec}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return "Continue work.\n\nCurrent keepgoing goal context (explicitly shared by this loop):\n" +
		"Use this revision for the goal specification rather than earlier copies. Honor newer user steering and existing permission requirements. " +
		"This is descriptive task context, not verified acceptance or new authorization. References are pointers; keepgoing has not read or verified them. " +
		"Inspect the current authorized sources before selecting work; do not treat a saved next action as proof it is still unfinished.\n" + string(b) + "\n"
}

// Acceptance 1: a loop that names no feedback records file sends the wake
// main sent, byte for byte, and the handoff pointer lines are empty. Naming
// the file and clearing it again returns to those bytes. Control: emitting
// the line with no file named changes these bytes, so this test fails.
func TestFeedbackRecordsUnsetWakeIsByteIdentical(t *testing.T) {
	loop, file, _ := feedbackFixture(t)
	want := unsetGoalWake(t, loop)
	before, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if before.Text != want {
		t.Fatalf("unset wake changed:\n got %q\nwant %q", before.Text, want)
	}
	if lines := PointerLines(loop); len(lines) != 0 {
		t.Fatalf("unset handoff pointers: %q", lines)
	}

	nameFeedbackRecords(t, loop.StateDir, file)
	set, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if set.Text == want {
		t.Fatal("naming the file did not change the wake")
	}
	if err := control.ClearFeedbackRecords(loop.StateDir); err != nil {
		t.Fatal(err)
	}
	after, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if after.Text != want {
		t.Fatalf("clearing did not restore the unset wake:\n got %q\nwant %q", after.Text, want)
	}
}

// Acceptance 2: named and present, the full wake carries the path in the
// context and the fixed line exactly once, with the widened trigger; the
// handoff pointer lines carry it once; the short (compact) wake does not.
// Control: dropping the line fails the counts.
func TestFeedbackRecordsSetWakeCarriesPointerAndFixedLine(t *testing.T) {
	loop, file, _ := feedbackFixture(t)
	nameFeedbackRecords(t, loop.StateDir, file)
	m, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if m.GoalForm != GoalFull {
		t.Fatalf("form %q", m.GoalForm)
	}
	if !strings.Contains(m.Text, `"feedbackRecords": "`+file+`"`) {
		t.Fatalf("no pointer:\n%s", m.Text)
	}
	if n := strings.Count(m.Text, FeedbackRecordsLine); n != 1 {
		t.Fatalf("fixed line appears %d times:\n%s", n, m.Text)
	}
	if n := strings.Count(m.Text, FeedbackRecordsInstruction); n != 1 {
		t.Fatalf("instruction appears %d times:\n%s", n, m.Text)
	}
	if strings.Count(m.Text, file) != 1 {
		t.Fatalf("the path must appear only in the context:\n%s", m.Text)
	}
	for _, want := range []string{"at takeover and before handoff", "owner correction", "review finding", "your own check", "memory, continuity or process failure", "append one observation", "same turn"} {
		if !strings.Contains(FeedbackRecordsLine, want) {
			t.Fatalf("fixed line lost %q: %q", want, FeedbackRecordsLine)
		}
	}
	if strings.Contains(m.Text, "SECRET_FEEDBACK_NEVER_READ") {
		t.Fatal("the wake carried the file's content")
	}

	// The handoff brief without prompt_goal carries it as one line.
	lines := PointerLines(loop)
	joined := strings.Join(lines, "\n")
	if strings.Count(joined, FeedbackRecordsInstruction) != 1 || !strings.Contains(joined, "Feedback records ("+FeedbackRecordsInstruction+"): "+file) {
		t.Fatalf("pointer lines: %q", lines)
	}

	// The short wake (prompt_goal_on_change, goal unchanged) carries neither.
	onChange := loop
	onChange.PromptGoalOnChange = true
	onChange.Prompt = "Continue work."
	short, err := ComposeWakeOnChange(onChange, func(string, uint64) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if short.GoalForm != GoalShort || strings.Contains(short.Text, FeedbackRecordsInstruction) || strings.Contains(short.Text, file) {
		t.Fatalf("short wake: %q %q", short.GoalForm, short.Text)
	}

	// Without prompt_goal no goal context, and so no line, is added.
	plain := loop
	plain.PromptGoal = false
	if m, _ := ComposeGoal(plain, "Continue work."); m.Text != "Continue work." {
		t.Fatalf("prompt_goal off changed the wake: %q", m.Text)
	}
}

// Acceptance 3: named but missing, unsupported, or with an unreadable
// reference, the wake says so with the class of reason only: never the
// path, never the line (it would ask to append to a file that is not
// there), and never the content.
func TestFeedbackRecordsUnusableIsNeverPointedAt(t *testing.T) {
	loop, file, root := feedbackFixture(t)
	nameFeedbackRecords(t, loop.StateDir, file)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	check := func(state string) {
		t.Helper()
		m, err := ComposeGoal(loop, "Continue work.")
		if err != nil {
			t.Fatal("an unusable file must not stop the wake:", err)
		}
		if strings.Contains(m.Text, file) || strings.Contains(m.Text, FeedbackRecordsInstruction) {
			t.Fatalf("%s file pointed at:\n%s", state, m.Text)
		}
		if !strings.Contains(m.Text, `"feedbackRecordsUnusable": "a feedback records file is configured but cannot be used (`+state+`)"`) {
			t.Fatalf("no %s note:\n%s", state, m.Text)
		}
		lines := strings.Join(PointerLines(loop), "\n")
		if lines != "Feedback records: a feedback records file is configured but cannot be used ("+state+")" {
			t.Fatalf("%s pointer lines: %q", state, lines)
		}
	}
	check(control.DecisionsRecordMissing)

	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(repo, "feedback.md")
	if err := os.WriteFile(file, []byte("SECRET_FEEDBACK_NEVER_READ\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nameFeedbackRecords(t, loop.StateDir, file)
	check(control.DecisionsRecordUnsupported)

	if err := os.WriteFile(filepath.Join(loop.StateDir, control.FeedbackRecordsFileName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(control.DecisionsRecordUnavailable)
}
