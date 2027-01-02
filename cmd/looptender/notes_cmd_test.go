package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/notes"
)

type notesFixture struct {
	*fixture
	stateDir string
	project  string
	note     string
}

const notesFictionalNote = "Tidy the example site\n☐ Check the links\n☐ Fix the footer\n"

func newNotesFixture(t *testing.T, person bool, answer string) *notesFixture {
	t.Helper()
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	n := &notesFixture{fixture: f, stateDir: cfg.Loop.StateDir, project: filepath.Join(f.dir, "example-project"), note: filepath.Join(f.dir, "note.txt")}
	if err := os.MkdirAll(filepath.Join(n.project, ".looptender"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n.note, []byte(notesFictionalNote), 0o600); err != nil {
		t.Fatal(err)
	}
	byPerson, input := startFirstSessionByPerson, notesConfirmInput
	startFirstSessionByPerson = func() bool { return person }
	notesConfirmInput = strings.NewReader(answer)
	t.Cleanup(func() { startFirstSessionByPerson, notesConfirmInput = byPerson, input })
	return n
}

func (n *notesFixture) notes(sub string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), []string{"notes", sub, "-c", n.cfg, "--project", n.project, "--stand-in-note", n.note}, &out, &errb)
	return code, out.String(), errb.String()
}

func (n *notesFixture) noteText(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(n.note)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (n *notesFixture) done(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(n.project, filepath.FromSlash(notes.ProgressFile)), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNotesLinkIsRefusedFromAnAgentSession(t *testing.T) {
	n := newNotesFixture(t, false, "yes\n")
	code, _, errs := n.notes("link")
	if code != exitFailed || !strings.Contains(errs, "a person's act") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	if link, err := notes.LoadLink(n.stateDir); err != nil || link != nil {
		t.Fatalf("a refused link left a record: %+v, %v", link, err)
	}
}

func TestNotesLinkNeedsATypedYes(t *testing.T) {
	n := newNotesFixture(t, true, "y\n")
	code, out, _ := n.notes("link")
	if code != exitFailed || !strings.Contains(out, "Not started") || !strings.Contains(out, "1. Check the links") {
		t.Fatalf("code %d, stdout %q", code, out)
	}
	if link, err := notes.LoadLink(n.stateDir); err != nil || link != nil {
		t.Fatalf("an unconfirmed link left a record: %+v, %v", link, err)
	}
}

func TestNotesLinkThenSyncTicksStepsAndReportsAHold(t *testing.T) {
	n := newNotesFixture(t, true, "yes\n")
	if code, out, errs := n.notes("link"); code != exitOK {
		t.Fatalf("link: code %d, stdout %q, stderr %q", code, out, errs)
	}
	goal, err := os.ReadFile(filepath.Join(n.stateDir, notesGoalFile))
	if err != nil || !strings.Contains(string(goal), "2. Fix the footer") || !strings.Contains(string(goal), notes.ProgressFile) {
		t.Fatalf("goal file: %q, %v", goal, err)
	}
	if code, _, errs := n.notes("link"); code != exitFailed || !strings.Contains(errs, "already has a note") {
		t.Fatalf("second link: code %d, stderr %q", code, errs)
	}
	n.done(t, `{"version":1,"done":[1]}`)
	if code, out, errs := n.notes("sync"); code != exitOK || !strings.Contains(out, "ticked 1 step(s)") {
		t.Fatalf("sync: code %d, stdout %q, stderr %q", code, out, errs)
	}
	if got, want := n.noteText(t), "Tidy the example site\n☑ Check the links\n☐ Fix the footer\n"; got != want {
		t.Fatalf("note after one step:\n%s", got)
	}
	if _, err := control.Update(n.stateDir, func(f *control.File) { f.AwaitingUser = true; f.Note = "a private hold note" }); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := n.notes("sync"); code != exitOK || !strings.Contains(out, "wrote the needs_person line") {
		t.Fatalf("sync at a hold: code %d, stdout %q, stderr %q", code, out, errs)
	}
	got := n.noteText(t)
	if !strings.HasSuffix(got, "\nLooptender: waiting for you. Open Looptender to answer.\n") || strings.Contains(got, "private hold note") {
		t.Fatalf("note at a hold:\n%s", got)
	}
}

func TestNotesSyncRefusesAnotherNote(t *testing.T) {
	n := newNotesFixture(t, true, "yes\n")
	if code, _, errs := n.notes("link"); code != exitOK {
		t.Fatalf("link: code %d, stderr %q", code, errs)
	}
	other := filepath.Join(n.dir, "other.txt")
	if err := os.WriteFile(other, []byte(notesFictionalNote), 0o600); err != nil {
		t.Fatal(err)
	}
	n.note = other
	n.done(t, `{"version":1,"done":[1]}`)
	if code, _, errs := n.notes("sync"); code != exitFailed || !strings.Contains(errs, "not the note") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	if got := n.noteText(t); got != notesFictionalNote {
		t.Fatalf("another note was written:\n%s", got)
	}
}
