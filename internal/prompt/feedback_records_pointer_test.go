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
	"github.com/looptender/looptender/internal/testpath"
)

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
	if !strings.Contains(m.Text, `"feedbackRecords": "`+testpath.InJSON(file)+`"`) {
		t.Fatalf("no pointer:\n%s", m.Text)
	}
	if n := strings.Count(m.Text, FeedbackRecordsLine); n != 1 {
		t.Fatalf("fixed line appears %d times:\n%s", n, m.Text)
	}
	if n := strings.Count(m.Text, FeedbackRecordsInstruction); n != 1 {
		t.Fatalf("instruction appears %d times:\n%s", n, m.Text)
	}
	if inJSON := testpath.InJSON(file); strings.Count(m.Text, inJSON) != 1 || (inJSON != file && strings.Contains(m.Text, file)) {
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

	lines := PointerLines(loop)
	joined := strings.Join(lines, "\n")
	if strings.Count(joined, FeedbackRecordsInstruction) != 1 || !strings.Contains(joined, "Feedback records ("+FeedbackRecordsInstruction+"): "+file) {
		t.Fatalf("pointer lines: %q", lines)
	}

	onChange := loop
	onChange.PromptGoalOnChange = true
	onChange.Prompt = "Continue work."
	short, err := ComposeWakeOnChange(onChange, WakeFacts{}, func(string, uint64) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if short.GoalForm != GoalShort || strings.Contains(short.Text, FeedbackRecordsInstruction) || testpath.Named(short.Text, file) {
		t.Fatalf("short wake: %q %q", short.GoalForm, short.Text)
	}

	plain := loop
	plain.PromptGoal = false
	if m, _ := ComposeGoal(plain, "Continue work."); m.Text != "Continue work." {
		t.Fatalf("prompt_goal off changed the wake: %q", m.Text)
	}
}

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
		if testpath.Named(m.Text, file) || strings.Contains(m.Text, FeedbackRecordsInstruction) {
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
