package notes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseGoalReadsATitleAndItsSteps(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		title string
		steps []string
		err   error
	}{
		{name: "plain lines", text: "Tidy the example site\nCheck the links\nFix the footer\n", title: "Tidy the example site", steps: []string{"Check the links", "Fix the footer"}},
		{name: "markers and blank lines", text: "\nTidy the example site\n\n☐ Check the links\n- [ ] Fix the footer\n• Write the summary\n2. Publish nothing\n", title: "Tidy the example site", steps: []string{"Check the links", "Fix the footer", "Write the summary", "Publish nothing"}},
		{name: "windows line endings", text: "Title\r\n- one\r\n- two\r\n", title: "Title", steps: []string{"one", "two"}},
		{name: "empty", text: "\n \n", err: ErrNoTitle},
		{name: "title only", text: "Title\n", err: ErrNoSteps},
		{name: "duplicate step", text: "Title\n- same\n- same\n", err: ErrDuplicateStep},
		{name: "long line", text: "Title\n" + strings.Repeat("a", MaxLineRunes+1), err: ErrLineTooLong},
		{name: "too many", text: "Title\n" + numbered(MaxSteps+1), err: ErrTooManySteps},
		{name: "too large", text: strings.Repeat("a\n", MaxNoteBytes), err: ErrNoteTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			goal, err := ParseGoal(tc.text)
			if !errors.Is(err, tc.err) {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
			if tc.err != nil {
				return
			}
			var steps []string
			for i, step := range goal.Steps {
				if step.Number != i+1 {
					t.Fatalf("step %d numbered %d", i, step.Number)
				}
				steps = append(steps, step.Text)
			}
			if goal.Title != tc.title || !reflect.DeepEqual(steps, tc.steps) {
				t.Fatalf("got %q %q, want %q %q", goal.Title, steps, tc.title, tc.steps)
			}
		})
	}
}

func numbered(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("step ")
		b.WriteString(strings.Repeat("i", i+1))
		b.WriteString("\n")
	}
	return b.String()
}

func TestReadProgressAcceptsOnlyStepNumbers(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []int
		invalid bool
	}{
		{name: "two done", content: `{"version":1,"done":[2,1,2]}`, want: []int{1, 2}},
		{name: "none done", content: `{"version":1,"done":[]}`, want: []int{}},
		{name: "out of range", content: `{"version":1,"done":[4]}`, invalid: true},
		{name: "zero", content: `{"version":1,"done":[0]}`, invalid: true},
		{name: "other version", content: `{"version":2,"done":[1]}`, invalid: true},
		{name: "text instead of numbers", content: `{"version":1,"done":["Check the links"]}`, invalid: true},
		{name: "not json", content: `step 1 is done`, invalid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			writeProgress(t, project, tc.content)
			got, err := ReadProgress(project, 3)
			if tc.invalid {
				if !errors.Is(err, ErrProgressInvalid) {
					t.Fatalf("error = %v, want invalid", err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	if got, err := ReadProgress(t.TempDir(), 3); err != nil || got != nil {
		t.Fatalf("missing file: got %v, %v", got, err)
	}
}

func TestReadProgressRefusesALink(t *testing.T) {
	project := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(elsewhere, []byte(`{"version":1,"done":[1]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, ".looptender"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(project, filepath.FromSlash(ProgressFile))); err != nil {
		t.Skip("links are not available here")
	}
	if _, err := ReadProgress(project, 3); !errors.Is(err, ErrProgressInvalid) {
		t.Fatalf("error = %v, want invalid", err)
	}
}

func writeProgress(t *testing.T, project, content string) {
	t.Helper()
	path := filepath.Join(project, filepath.FromSlash(ProgressFile))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPlanWritesEachFactOnce(t *testing.T) {
	steps := []Step{{1, "one"}, {2, "two"}, {3, "three"}}
	reset := time.Date(2031, 3, 4, 14, 30, 0, 0, time.UTC)
	cases := []struct {
		name   string
		link   Link
		done   []int
		status Status
		want   []string
	}{
		{name: "nothing yet", link: Link{Steps: steps}, status: Status{Kind: StatusWorking}},
		{name: "first step", link: Link{Steps: steps}, done: []int{1}, status: Status{Kind: StatusWorking}, want: []string{"tick 1"}},
		{name: "already ticked", link: Link{Steps: steps, Ticked: []int{1}}, done: []int{1, 3}, status: Status{Kind: StatusWorking}, want: []string{"tick 3"}},
		{name: "limit with a reset", link: Link{Steps: steps}, status: Status{Kind: StatusLimit, ResetsAt: reset}, want: []string{"line Looptender: paused at a usage limit. It continues by itself at 14:30 on 4 Mar."}},
		{name: "limit without a reset", link: Link{Steps: steps}, status: Status{Kind: StatusLimit}, want: []string{"line Looptender: paused at a usage limit. It continues by itself when the limit resets."}},
		{name: "same limit again", link: Link{Steps: steps, LastLine: "limit:1930401000", LineCount: 1}, status: Status{Kind: StatusLimit, ResetsAt: reset}},
		{name: "needs a person", link: Link{Steps: steps}, status: Status{Kind: StatusNeedsPerson}, want: []string{"line Looptender: waiting for you. Open Looptender to answer."}},
		{name: "working after a hold", link: Link{Steps: steps, LastLine: "needs_person", LineCount: 1}, status: Status{Kind: StatusWorking}, want: []string{"line Looptender: working again."}},
		{name: "working stays quiet", link: Link{Steps: steps, LastLine: "working", LineCount: 2}, status: Status{Kind: StatusWorking}},
		{name: "last step and finished", link: Link{Steps: steps, Ticked: []int{1, 2}}, done: []int{1, 2, 3}, status: Status{Kind: StatusDone}, want: []string{"tick 3", "line Looptender: finished."}},
		{name: "line cap", link: Link{Steps: steps, LastLine: "working", LineCount: MaxLines}, status: Status{Kind: StatusStopped}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, write := range Plan(tc.link, tc.done, tc.status, time.UTC) {
				if write.Kind == WriteTick {
					got = append(got, "tick "+string(rune('0'+write.Step.Number)))
				} else {
					got = append(got, "line "+write.Text)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	if key, _ := statusLine(Link{}, Status{Kind: StatusLimit, ResetsAt: reset}, time.UTC); key != "limit:1930401000" {
		t.Fatalf("limit key = %q", key)
	}
}

const fictionalNote = "Tidy the example site\n☐ Check the links\n☐ Fix the footer\n☐ Write the summary\nA line the person wrote.\n"

func startFromStandIn(t *testing.T) (stateDir, project string, note Ref) {
	t.Helper()
	stateDir, project = t.TempDir(), t.TempDir()
	note = Ref{Kind: StandInKind, ID: filepath.Join(t.TempDir(), "note.txt")}
	if err := os.WriteFile(note.ID, []byte(fictionalNote), 0o600); err != nil {
		t.Fatal(err)
	}
	text, err := StandIn{}.Read(context.Background(), note)
	if err != nil {
		t.Fatal(err)
	}
	goal, err := ParseGoal(text)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateLink(stateDir, note, goal, time.Date(2031, 3, 4, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return stateDir, project, note
}

func noteText(t *testing.T, note Ref) string {
	t.Helper()
	raw, err := os.ReadFile(note.ID)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSyncTicksStepsAndLeavesThePersonsLines(t *testing.T) {
	stateDir, project, note := startFromStandIn(t)
	ctx := context.Background()
	writeProgress(t, project, `{"version":1,"done":[2]}`)
	result, err := Sync(ctx, stateDir, project, StandIn{}, Status{Kind: StatusWorking}, time.UTC)
	if err != nil || !reflect.DeepEqual(result.Ticked, []int{2}) || result.Line != "" {
		t.Fatalf("first sync: %+v, %v", result, err)
	}
	want := "Tidy the example site\n☐ Check the links\n☑ Fix the footer\n☐ Write the summary\nA line the person wrote.\n"
	if got := noteText(t, note); got != want {
		t.Fatalf("note after one tick:\n%s", got)
	}
	result, err = Sync(ctx, stateDir, project, StandIn{}, Status{Kind: StatusWorking}, time.UTC)
	if err != nil || len(result.Ticked) != 0 || noteText(t, note) != want {
		t.Fatalf("second sync changed the note: %+v, %v", result, err)
	}
	writeProgress(t, project, `{"version":1,"done":[1,2,3]}`)
	result, err = Sync(ctx, stateDir, project, StandIn{}, Status{Kind: StatusDone}, time.UTC)
	if err != nil || !reflect.DeepEqual(result.Ticked, []int{1, 3}) || result.Line != "done" {
		t.Fatalf("last sync: %+v, %v", result, err)
	}
	want = "Tidy the example site\n☑ Check the links\n☑ Fix the footer\n☑ Write the summary\nA line the person wrote.\n\nLooptender: finished.\n"
	if got := noteText(t, note); got != want {
		t.Fatalf("note at the end:\n%s", got)
	}
}

func TestSyncNeverReadsTheNoteAgain(t *testing.T) {
	stateDir, project, note := startFromStandIn(t)
	if err := os.WriteFile(note.ID, []byte("Another title\n☐ Check the links\n☐ A step added later\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeProgress(t, project, `{"version":1,"done":[1]}`)
	writer := &recordingWriter{}
	if _, err := Sync(context.Background(), stateDir, project, writer, Status{Kind: StatusNeedsPerson}, time.UTC); err != nil {
		t.Fatal(err)
	}
	want := []string{"tick 1 Check the links", "line Looptender: waiting for you. Open Looptender to answer."}
	if !reflect.DeepEqual(writer.calls, want) {
		t.Fatalf("calls = %q, want %q", writer.calls, want)
	}
	link, err := LoadLink(stateDir)
	if err != nil || link.Title != "Tidy the example site" || len(link.Steps) != 3 {
		t.Fatalf("link changed: %+v, %v", link, err)
	}
}

type recordingWriter struct {
	calls    []string
	failLine bool
	failTick bool
}

func (w *recordingWriter) Tick(_ context.Context, _ Ref, step Step) error {
	if w.failTick {
		return errors.New("tick failed")
	}
	w.calls = append(w.calls, "tick "+string(rune('0'+step.Number))+" "+step.Text)
	return nil
}

func (w *recordingWriter) Line(_ context.Context, _ Ref, text string) error {
	if w.failLine {
		return errors.New("line outcome unknown")
	}
	w.calls = append(w.calls, "line "+text)
	return nil
}

func TestSyncRetriesAFailedTickButNeverAFailedLine(t *testing.T) {
	stateDir, project, _ := startFromStandIn(t)
	ctx := context.Background()
	writeProgress(t, project, `{"version":1,"done":[1]}`)
	writer := &recordingWriter{failTick: true}
	if _, err := Sync(ctx, stateDir, project, writer, Status{Kind: StatusWorking}, time.UTC); err == nil {
		t.Fatal("a failed tick was not reported")
	}
	writer.failTick, writer.failLine = false, true
	if _, err := Sync(ctx, stateDir, project, writer, Status{Kind: StatusNeedsPerson}, time.UTC); err == nil {
		t.Fatal("a failed line was not reported")
	}
	writer.failLine = false
	if _, err := Sync(ctx, stateDir, project, writer, Status{Kind: StatusNeedsPerson}, time.UTC); err != nil {
		t.Fatal(err)
	}
	if want := []string{"tick 1 Check the links"}; !reflect.DeepEqual(writer.calls, want) {
		t.Fatalf("calls = %q, want %q", writer.calls, want)
	}
}

func TestSyncWritesNothingOnAnInvalidProgressFile(t *testing.T) {
	stateDir, project, note := startFromStandIn(t)
	writeProgress(t, project, `{"version":1,"done":[9]}`)
	if _, err := Sync(context.Background(), stateDir, project, StandIn{}, Status{Kind: StatusNeedsPerson}, time.UTC); !errors.Is(err, ErrProgressInvalid) {
		t.Fatalf("error = %v, want invalid", err)
	}
	if got := noteText(t, note); got != fictionalNote {
		t.Fatalf("note changed:\n%s", got)
	}
}

func TestALoopHasOneNote(t *testing.T) {
	stateDir, _, note := startFromStandIn(t)
	goal, err := ParseGoal(fictionalNote)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateLink(stateDir, note, goal, time.Now()); !errors.Is(err, ErrLinkExists) {
		t.Fatalf("error = %v, want exists", err)
	}
	if _, err := Sync(context.Background(), t.TempDir(), t.TempDir(), StandIn{}, Status{Kind: StatusWorking}, time.UTC); !errors.Is(err, ErrNoLink) {
		t.Fatalf("error = %v, want no link", err)
	}
}

func TestStandInTickNeedsExactlyOneMatchingLine(t *testing.T) {
	note := Ref{Kind: StandInKind, ID: filepath.Join(t.TempDir(), "note.txt")}
	if err := os.WriteFile(note.ID, []byte("Title\n☐ same\n☐ same\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, step := range []Step{{1, "same"}, {2, "absent"}} {
		if err := (StandIn{}).Tick(context.Background(), note, step); !errors.Is(err, ErrStepNotFound) {
			t.Fatalf("step %q: error = %v", step.Text, err)
		}
	}
}
