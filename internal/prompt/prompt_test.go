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

func TestCurrentGoalIsOptInAndReread(t *testing.T) {
	loop := config.Loop{Name: "example-loop", StateDir: t.TempDir(), Prompt: "Read the current authorized roadmap."}
	spec := control.GoalSpec{Title: "fictional-private-old-title", ObjectiveRefs: []string{"missing-objective.md"}, AcceptanceRefs: []string{"missing-acceptance.md"}}
	g, err := control.WriteGoal(loop.StateDir, loop.Name, "", spec, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := Wake(loop); err != nil || text != loop.Prompt {
		t.Fatalf("legacy: %q %v", text, err)
	}
	loop.PromptGoal = true
	first, err := Wake(loop)
	if err != nil || !strings.Contains(first, spec.Title) || !strings.Contains(first, `"revision": 1`) {
		t.Fatalf("first: %q %v", first, err)
	}
	spec.Title = "fictional-private-current-title"
	spec.NextAction = &control.GoalNextAction{Summary: "Inspect current evidence"}
	if _, err := control.WriteGoal(loop.StateDir, loop.Name, "", spec, g.ID, 1); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(loop.StateDir, control.GoalName))
	current, err := Wake(loop)
	if err != nil || !strings.Contains(current, spec.Title) || !strings.Contains(current, `"revision": 2`) || !strings.Contains(current, g.ID) || strings.Contains(current, "fictional-private-old-title") {
		t.Fatalf("current: %q %v", current, err)
	}
	after, _ := os.ReadFile(filepath.Join(loop.StateDir, control.GoalName))
	if string(before) != string(after) {
		t.Fatal("render changed goal state")
	}
	// Missing reference files succeed: references are never dereferenced.
	if !strings.Contains(current, "missing-objective.md") {
		t.Fatal("reference omitted")
	}
}

func TestUnavailableGoalRefusesWithoutPrivateErrors(t *testing.T) {
	for _, kind := range []string{"missing", "corrupt", "foreign", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			loop := config.Loop{Name: "example-loop", StateDir: t.TempDir(), Prompt: "scaffold", PromptGoal: true}
			path := filepath.Join(loop.StateDir, control.GoalName)
			switch kind {
			case "corrupt":
				if err := os.WriteFile(path, []byte("fictional-private-invalid-input"), 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign":
				spec := control.GoalSpec{Title: "fictional-private-title", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}
				if _, err := control.WriteGoal(loop.StateDir, "other-loop", "", spec, "", 0); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink("missing", path); err != nil {
					t.Skip("symlink unavailable")
				}
			}
			text, err := Wake(loop)
			if text != "" || err == nil || strings.Contains(err.Error(), "fictional-private") || strings.Contains(err.Error(), loop.StateDir) {
				t.Fatalf("%q %v", text, err)
			}
			loop.PromptGoal = false
			if text, err := Wake(loop); err != nil || text != "scaffold" {
				t.Fatalf("opt out: %q %v", text, err)
			}
		})
	}
}

func TestWithChildErrorsIsFixedWording(t *testing.T) {
	m := Message{Text: "Continue the fictional loop.", GoalID: "goal_example", GoalRevision: 2}
	for _, n := range []int{0, -1} {
		if got := WithChildErrors(m, n); got != m {
			t.Fatalf("n=%d changed the message: %+v", n, got)
		}
	}
	got := WithChildErrors(m, 3)
	want := "Continue the fictional loop.\n\n[keepgoing:child-errors count=3]\n" +
		"keepgoing notice: 3 direct child thread(s) of this thread were in an error state at this check. " +
		"keepgoing has not retried, messaged or stopped them and has not read their content. " +
		"You own that work. " + childReview +
		"This notice is sent once when a child newly enters an error state.\n"
	if got.Text != want || got.GoalID != m.GoalID || got.GoalRevision != m.GoalRevision {
		t.Fatalf("got %q", got.Text)
	}
}

// The wake that errored children cause carries the notice alone: no task
// prompt and no goal, and it says other children are still running.
func TestChildErrorsOnlyIsFixedWordingWithoutATaskPrompt(t *testing.T) {
	got := ChildErrorsOnly(2, 3)
	want := "[keepgoing:child-errors count=2 running=3]\n" +
		"keepgoing notice: 2 direct child thread(s) of this thread were in an error state at this check, and 3 other direct child thread(s) are still running. " +
		"keepgoing has not retried, messaged or stopped any of them and has not read their content. " +
		"This is not an instruction to continue the task: the running children are still working. " +
		"You own the errored work. " + childReview +
		"This notice is sent once when a child newly enters an error state.\n"
	if got.Text != want || got.GoalID != "" || got.GoalRevision != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestWakeHeaderIsFixedWording(t *testing.T) {
	const want = "Automatic looptender wake for loop example-loop: not a new instruction from a person and not an approval."
	if got := WakeHeader("example-loop"); got != want {
		t.Fatalf("%q", got)
	}
	m := WithWakeHeader("example-loop", Message{Text: "Continue the fictional task.", GoalID: "goal_example", GoalRevision: 2})
	if m.Text != want+"\n\nContinue the fictional task." || m.GoalID != "goal_example" || m.GoalRevision != 2 {
		t.Fatalf("%+v", m)
	}
}

func TestChildNoticesSeparateExecutionFromObligations(t *testing.T) {
	for name, m := range map[string]Message{
		"ordinary":             WithChildErrors(Message{Text: "Continue fictional authorized work.", GoalID: "goal_example", GoalRevision: 2}, 2),
		"notice-only":          ChildErrorsOnly(2, 1),
		"ordinary-recovery":    WithChildErrorsRetried(Message{Text: "Continue fictional authorized work."}, 2, 1),
		"notice-only-recovery": ChildErrorsOnlyRetried(2, 1, 1),
	} {
		t.Run(name, func(t *testing.T) {
			for _, required := range []string{"structured execution and pending input separately", "explicit assignment outcome", "Idle, error or disappearance is not completion", "newer owner direction", "do not replay completed or superseded work", "duplicate a running retry, or clear a hold"} {
				if !strings.Contains(m.Text, required) {
					t.Fatalf("missing reconciliation boundary %q: %s", required, m.Text)
				}
			}
			if strings.Contains(m.Text, "decide whether to retry or replace") {
				t.Fatal("status alone still directs replay/replacement")
			}
			if strings.HasPrefix(name, "notice-only") {
				if !m.NoticeOnly || strings.Contains(m.Text, "Continue fictional") || !strings.Contains(m.Text, "not an instruction to continue the task") {
					t.Fatal(m)
				}
			}
			if name == "ordinary" && (m.GoalID != "goal_example" || m.GoalRevision != 2) {
				t.Fatal("guidance changed goal metadata")
			}
		})
	}
}

// Lanes at a usage limit are one line in the child-error notice, with the
// window and the reset, and nothing when none is.
func TestWithLimitedLanes(t *testing.T) {
	at := time.Date(2026, 11, 28, 4, 0, 0, 0, time.UTC)
	m := WithLimitedLanes(Message{Text: "x"}, 16, at, "weekly limit (all models)")
	if !strings.Contains(m.Text, "[keepgoing:lanes-limited count=16 resets=2026-11-28T04:00:00Z]") || strings.Count(m.Text, "looptender notice:") != 1 || strings.Contains(m.Text[strings.Index(m.Text, "[keepgoing:lanes-limited"):], "keepgoing notice") || !strings.Contains(m.Text, "weekly limit (all models)") {
		t.Fatalf("%q", m.Text)
	}
	if WithLimitedLanes(Message{Text: "x"}, 0, at, "w").Text != "x" {
		t.Fatal("a line for no lane")
	}
}

// A decisions record is carried as a pointer in the goal context, only with
// prompt_goal, and an unreadable reference never stops a wake.
func TestGoalContextCarriesDecisionsRecordPointer(t *testing.T) {
	loop := config.Loop{Name: "example-loop", StateDir: t.TempDir(), Prompt: "Continue the fictional task."}
	spec := control.GoalSpec{Title: "fictional", ObjectiveRefs: []string{"o.md"}, AcceptanceRefs: []string{"a.md"}}
	if _, err := control.WriteGoal(loop.StateDir, loop.Name, "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	folder, _ := filepath.EvalSymlinks(t.TempDir())
	record := filepath.Join(folder, "decisions.md")
	r := control.DecisionsRecord{Path: record, By: "person", NamedAt: time.Now().UTC(), Baseline: control.DecisionsRecordStamp{ModTime: time.Now().UTC()}}
	if err := control.SaveDecisionsRecord(loop.StateDir, r); err != nil {
		t.Fatal(err)
	}
	if text, _ := Wake(loop); strings.Contains(text, record) {
		t.Fatal("pointer sent without prompt_goal")
	}
	loop.PromptGoal = true
	text, err := Wake(loop)
	if err != nil || !strings.Contains(text, `"decisionsRecord": "`+record+`"`) {
		t.Fatalf("with prompt_goal: %v %s", err, text)
	}
	// A missing record is still pointed at: the agent may create it.
	if text, _ := Wake(loop); !strings.Contains(text, `"decisionsRecord": "`+record+`"`) {
		t.Fatalf("missing: %s", text)
	}
	// An unsupported record is not: the wake says only that one is
	// configured and cannot be used.
	os.Mkdir(filepath.Join(folder, ".git"), 0o700)
	os.WriteFile(record, nil, 0o600)
	text, err = Wake(loop)
	if err != nil || strings.Contains(text, record) || !strings.Contains(text, `"decisionsRecordUnusable": "a decisions record is configured but cannot be used (unsupported)"`) {
		t.Fatalf("unsupported: %v %s", err, text)
	}
	// The command's observer decides, when it sets one.
	previous := DecisionsRecordObserver
	DecisionsRecordObserver = func(config.Loop, string) control.DecisionsRecordObservation {
		return control.DecisionsRecordObservation{State: control.DecisionsRecordUnsupported, Reason: "probe-reason"}
	}
	os.RemoveAll(filepath.Join(folder, ".git"))
	if text, _ := Wake(loop); strings.Contains(text, record) || strings.Contains(text, "probe-reason") || !strings.Contains(text, "(unsupported)") {
		t.Fatalf("observer: %s", text)
	}
	DecisionsRecordObserver = previous
	os.WriteFile(filepath.Join(loop.StateDir, control.DecisionsRecordFileName), []byte("{"), 0o600)
	if text, err := Wake(loop); err != nil || strings.Contains(text, record) || !strings.Contains(text, "cannot be used (unavailable)") {
		t.Fatalf("unreadable reference: %v %s", err, text)
	}
}

func TestHostOverloadOnly(t *testing.T) {
	cases := []struct {
		running    int
		wantHeader string
		wantLanes  string
	}{
		{0, "[keepgoing:host-load lanes=0]\n", "0 lanes running"},
		{1, "[keepgoing:host-load lanes=1]\n", "1 lane running"},
		{3, "[keepgoing:host-load lanes=3]\n", "3 lanes running"},
		{-1, "[keepgoing:host-load lanes=0]\n", "0 lanes running"},
	}
	for _, tc := range cases {
		m := HostOverloadOnly(tc.running)
		if !m.NoticeOnly {
			t.Fatalf("running=%d: expected NoticeOnly", tc.running)
		}
		if !strings.HasPrefix(m.Text, tc.wantHeader) {
			t.Fatalf("running=%d: missing header %q in %q", tc.running, tc.wantHeader, m.Text)
		}
		for _, sub := range []string{tc.wantLanes, "do not start new lanes or heavy commands", "looptender admission check", "75"} {
			if !strings.Contains(m.Text, sub) {
				t.Fatalf("running=%d: missing %q in %q", tc.running, sub, m.Text)
			}
		}
		for _, bad := range []string{"keep going", "thr_"} {
			if strings.Contains(m.Text, bad) {
				t.Fatalf("running=%d: unexpected %q in %q", tc.running, bad, m.Text)
			}
		}
	}
}
