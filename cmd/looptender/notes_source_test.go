package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/notesource"
)

type fictionalNotes struct {
	folders   []string
	folderErr error
	listErr   error
	shared    bool
	notes     []notesource.Listed
	texts     map[string][]string
	lists     int
	textReads []string
	bodies    map[string]string
	bodyReads []string
	made      []string
	makeErr   error
	setErr    error
	edited    bool
	afterBody func()
	sets      int
}

func (n *fictionalNotes) body(_ context.Context, folderID, noteID string) (string, error) {
	n.bodyReads = append(n.bodyReads, noteID)
	body, ok := n.bodies[noteID]
	if folderID != "x-example://folder/1" || !ok {
		return "", errNotesNoAnswer
	}
	if n.afterBody != nil {
		n.afterBody()
	}
	return body, nil
}

func (n *fictionalNotes) setBody(_ context.Context, folderID, noteID, stamp, body string) (bool, error) {
	n.sets++
	if n.setErr != nil {
		return false, n.setErr
	}
	for i := range n.notes {
		if n.notes[i].ID != noteID {
			continue
		}
		if n.edited || stamp != notesource.LocalStamp(n.notes[i].Modified, time.Local) {
			return false, nil
		}
		n.bodies[noteID] = body
		n.notes[i].Modified = n.notes[i].Modified.Add(time.Second)
		return true, nil
	}
	return false, errNotesNoAnswer
}

func (n *fictionalNotes) makeNote(_ context.Context, folderID, body string) (string, error) {
	n.made = append(n.made, body)
	if n.makeErr != nil || folderID != "x-example://folder/1" {
		return "", errNotesNoAnswer
	}
	id := "x-example://note/own"
	n.notes = append(n.notes, notesource.Listed{ID: id, Modified: goalOfferT0})
	n.bodies[id] = body
	n.texts[id] = []string{"Looptender: fictional first line"}
	return id, nil
}

func (n *fictionalNotes) makeFolder(_ context.Context, name string) (string, error) {
	if n.folderErr != nil {
		return "", n.folderErr
	}
	n.folders = append(n.folders, name)
	return "x-example://folder/1", nil
}

func (n *fictionalNotes) list(_ context.Context, folderID string) (notesource.Listing, error) {
	n.lists++
	if n.listErr != nil || folderID != "x-example://folder/1" {
		return notesource.Listing{}, errNotesNoAnswer
	}
	return notesource.Listing{FolderShared: n.shared, Notes: append([]notesource.Listed(nil), n.notes...)}, nil
}

func (n *fictionalNotes) text(_ context.Context, folderID, noteID string) (string, error) {
	n.textReads = append(n.textReads, noteID)
	left := n.texts[noteID]
	if folderID != "x-example://folder/1" || len(left) == 0 {
		return "", errNotesNoAnswer
	}
	if len(left) > 1 {
		n.texts[noteID] = left[1:]
	}
	return left[0], nil
}

func (n *fictionalNotes) put(id string, changed time.Time, text string) {
	for i := range n.notes {
		if n.notes[i].ID == id {
			n.notes[i].Modified = changed
			n.texts[id] = []string{text}
			return
		}
	}
	n.notes = append(n.notes, notesource.Listed{ID: id, Modified: changed})
	n.texts[id] = []string{text}
}

type notesFixture struct {
	goalFixture
	app *fictionalNotes
	now *time.Time
	dir string
}

const (
	fictionalNoteGoal = "Tidy the example site\nMake the footer links of the fictional-note site work."
	fictionalNoteID   = "x-example://note/1"
)

func newNotesFixture(t *testing.T) notesFixture {
	t.Helper()
	f := notesFixture{goalFixture: newGoalFixture(t, "example-from-a-note"), app: &fictionalNotes{texts: map[string][]string{}, bodies: map[string]string{}}}
	now := goalOfferT0
	f.now = &now
	f.dir = filepath.Join(f.root, "own-state", "notes-source")
	oldDir, oldNow, oldMac, oldPerson, oldReader, oldReviewNow := notesSourceDir, notesNow, notesOnAMac, notesEnableByPerson, notesReader, goalsReviewNow
	t.Cleanup(func() {
		notesSourceDir, notesNow, notesOnAMac, notesEnableByPerson, notesReader, goalsReviewNow = oldDir, oldNow, oldMac, oldPerson, oldReader, oldReviewNow
	})
	notesSourceDir = func() (string, error) { return f.dir, nil }
	notesNow = func() time.Time { return *f.now }
	goalsReviewNow = func() time.Time { return *f.now }
	notesOnAMac = func() bool { return true }
	notesEnableByPerson = func() bool { return true }
	notesReader = f.app
	nameDevice(t, "example-mac")
	return f
}

func (f notesFixture) enable(typed string, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := notesEnable(env{context.Background(), &out, &errOut}, append([]string{"--project", f.project}, args...), &typedLines{[]string{typed}})
	return code, out.String(), errOut.String()
}

func (f notesFixture) run(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := notesCommand(env{context.Background(), &out, &errOut}, args)
	return code, out.String(), errOut.String()
}

func (f notesFixture) review(typed ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := goalsReview(env{context.Background(), &out, &errOut}, goalsReviewOptions{agent: "claude", name: f.name}, &typedLines{typed}, f.lookPath)
	return code, out.String(), errOut.String()
}

func (f notesFixture) on(t *testing.T) {
	t.Helper()
	if code, out, errOut := f.enable("yes"); code != exitOK {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

func (f notesFixture) offers(t *testing.T) []goalOfferEntry {
	t.Helper()
	dir, err := goalOffersDir()
	if err != nil {
		t.Fatal(err)
	}
	h, err := acquireGoalOffers(dir, *f.now)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	return h.rec.Entries
}

func TestNotesEnableIsRefusedFromAnAgentSession(t *testing.T) {
	f := newNotesFixture(t)
	notesEnableByPerson = func() bool { return false }
	code, out, errOut := f.enable("yes")
	if code != exitFailed || !strings.Contains(errOut, "a person's step") || out != "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if len(f.app.folders) != 0 || f.app.lists != 0 {
		t.Fatalf("Notes was asked: %+v", f.app)
	}
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Fatalf("a record was written: %v", err)
	}
}

func TestNotesEnableIsRefusedByTheMarkersOfAnAgentSession(t *testing.T) {
	for _, name := range []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"} {
		f := newNotesFixture(t)
		for _, clear := range []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"} {
			t.Setenv(clear, "")
		}
		t.Setenv(name, "fictional-marker")
		notesEnableByPerson = func() bool { return !fromAgentSession() }
		if code, _, errOut := f.enable("yes"); code != exitFailed || !strings.Contains(errOut, "a person's step") || len(f.app.folders) != 0 {
			t.Errorf("%s: %d %s", name, code, errOut)
		}
	}
}

func TestNotesEnableNeedsATypedYesAndAMac(t *testing.T) {
	f := newNotesFixture(t)
	code, out, _ := f.enable("y")
	if code != exitFailed || !strings.Contains(out, "Not turned on. Nothing changed.") || len(f.app.folders) != 0 {
		t.Fatalf("%d\n%s", code, out)
	}
	for _, want := range []string{`one Notes folder named "Looptender"`, f.project, `"build it"`, "and nothing else in Notes", "opens no attachment", "It never removes or changes your text", "one note of its own in the same folder", "That question is yours to answer"} {
		if !strings.Contains(out, want) {
			t.Errorf("the review lacks %q\n%s", want, out)
		}
	}
	notesOnAMac = func() bool { return false }
	if code, _, errOut := f.enable("yes"); code != exitFailed || !strings.Contains(errOut, "only on a Mac") || len(f.app.folders) != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Fatalf("a record was written: %v", err)
	}
}

func TestNotesEnableRefusesSettingsItCannotUse(t *testing.T) {
	f := newNotesFixture(t)
	for name, args := range map[string][]string{
		"a phrase of one character": {"--phrase", "x"},
		"a folder name like a flag": {"--folder", "-e"},
		"an empty folder name":      {"--folder", ""},
		"a folder name with a tab":  {"--folder", "a\tb"},
		"a padded folder name":      {"--folder", " Goals"},
	} {
		if code, _, errOut := f.enable("yes", args...); code != exitUsage || !strings.Contains(errOut, "Nothing changed") {
			t.Errorf("%s: %d %s", name, code, errOut)
		}
	}
	var out, errOut bytes.Buffer
	if code := notesEnable(env{context.Background(), &out, &errOut}, []string{"--project", filepath.Join(f.root, "absent")}, &typedLines{[]string{"yes"}}); code != exitUsage {
		t.Errorf("an absent project: %d %s", code, errOut.String())
	}
	if len(f.app.folders) != 0 {
		t.Fatalf("a folder was made: %v", f.app.folders)
	}
}

func TestNotesEnableCreatesOneFolderAndKeepsItAfterOffAndOn(t *testing.T) {
	f := newNotesFixture(t)
	code, out, errOut := f.enable("yes", "--folder", "Example goals", "--phrase", "Go  Ahead")
	if code != exitOK || !strings.Contains(out, `Turned on. Write a goal as a note in the Notes folder "Example goals" and end it with a line that says "Go Ahead".`) {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	rec, err := readNotesSource()
	if err != nil || !rec.On || rec.FolderID != "x-example://folder/1" || rec.FolderName != "Example goals" || rec.Project != f.project || rec.Phrase != "Go Ahead" || rec.Device != "example-mac" {
		t.Fatalf("%+v %v", rec, err)
	}
	if code, out, _ := f.run("status"); code != exitOK || !strings.Contains(out, "Example goals") || !strings.Contains(out, f.project) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := f.run("off"); code != exitOK || !strings.Contains(out, "The folder and its notes stay as they are.") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, notesOffSentence) || f.app.lists != 0 {
		t.Fatalf("%d %s, %d listings", code, out, f.app.lists)
	}
	code, out, _ = f.enable("yes", "--folder", "Another name")
	if code != exitOK || !strings.Contains(out, "no new folder is made") || len(f.app.folders) != 1 {
		t.Fatalf("%d, folders %v\n%s", code, f.app.folders, out)
	}
	if rec, _ := readNotesSource(); !rec.On || rec.FolderName != "Example goals" || rec.Phrase != goalinbox.DefaultPhrase {
		t.Fatalf("%+v", rec)
	}
}

func TestNotesEnableRecordsNothingWhenTheFolderIsNotConfirmed(t *testing.T) {
	f := newNotesFixture(t)
	f.app.folderErr = errNotesNoAnswer
	code, _, errOut := f.enable("yes")
	if code != exitFailed || !strings.Contains(errOut, "does not try again by itself") {
		t.Fatalf("%d %s", code, errOut)
	}
	if rec, err := readNotesSource(); err != nil || rec.On || rec.FolderID != "" {
		t.Fatalf("%+v %v", rec, err)
	}
}

func TestNotesReadOffersAReadyNoteAndReadsTextOnlyWhenNewChangedOrQuiet(t *testing.T) {
	f := newNotesFixture(t)
	f.on(t)
	f.app.put(fictionalNoteID, goalOfferT0.Add(-time.Hour), fictionalNoteGoal+"\n\nBuild it.\n")
	f.app.put("x-example://note/writing", goalOfferT0.Add(-time.Minute), "A fictional plan that is still being written")
	f.app.put("x-example://note/shared", goalOfferT0.Add(-time.Hour), "Shared fictional text\nbuild it")
	f.app.put("x-example://note/locked", goalOfferT0.Add(-time.Hour), "Locked fictional text\nbuild it")
	f.app.notes[2].Shared, f.app.notes[3].Locked = true, true

	code, out, errOut := f.run("read")
	if code != exitOK || !strings.Contains(out, "Notes in the folder: 4. Offered for a review: 1. Still being written: 1. Unchanged since the last read: 0. Read and not offered: 0. Shared or locked, not read: 2.") || !strings.Contains(out, "Run looptender goals review") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if strings.Contains(out, "fictional") || strings.Contains(out, "x-example") {
		t.Errorf("the output names a note or shows its text\n%s", out)
	}
	if got := strings.Join(f.app.textReads, " "); got != fictionalNoteID+" x-example://note/writing" {
		t.Fatalf("text read of: %s", got)
	}
	offers := f.offers(t)
	if len(offers) != 1 || offers[0].Source != "notes" || offers[0].Identity != fictionalNoteID || offers[0].Goal != fictionalNoteGoal || offers[0].Readiness != goalinbox.ReadyPhrase ||
		offers[0].Project != f.project || offers[0].Device != "example-mac" || offers[0].Reference != notesource.Stamp(goalOfferT0.Add(-time.Hour)) {
		t.Fatalf("%+v", offers)
	}

	*f.now = goalOfferT0.Add(5 * time.Minute)
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Offered for a review: 0. Still being written: 1. Unchanged since the last read: 1.") || len(f.app.textReads) != 2 {
		t.Fatalf("%d, reads %v\n%s", code, f.app.textReads, out)
	}

	*f.now = goalOfferT0.Add(10 * time.Minute)
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Offered for a review: 1. Still being written: 0. Unchanged since the last read: 1.") {
		t.Fatalf("%d\n%s", code, out)
	}
	if len(f.app.textReads) != 3 || f.app.textReads[2] != "x-example://note/writing" {
		t.Fatalf("reads %v", f.app.textReads)
	}
	if offers := f.offers(t); len(offers) != 2 || offers[1].Readiness != goalinbox.ReadyQuiet {
		t.Fatalf("%+v", offers)
	}

	*f.now = goalOfferT0.Add(time.Hour)
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Unchanged since the last read: 2.") || len(f.app.textReads) != 3 {
		t.Fatalf("%d, reads %v\n%s", code, f.app.textReads, out)
	}

	f.app.put("x-example://note/writing", goalOfferT0.Add(59*time.Minute), "A fictional plan that changed\nbuild it")
	if code, out, _ := f.run("read"); code != exitOK || len(f.app.textReads) != 4 || !strings.Contains(out, "Unchanged since the last read: 1.") {
		t.Fatalf("%d, reads %v\n%s", code, f.app.textReads, out)
	}
	f.app.notes = f.app.notes[:1]
	f.run("read")
	if rec, _ := readNotesSource(); len(rec.Marks) != 1 {
		t.Fatalf("marks kept for notes that are gone: %+v", rec.Marks)
	}
}

func TestNotesReadReadsNoTextWhenTheFolderIsSharedUnlistedOrOnAnotherDevice(t *testing.T) {
	f := newNotesFixture(t)
	f.on(t)
	f.app.put(fictionalNoteID, goalOfferT0.Add(-time.Hour), fictionalNoteGoal+"\nbuild it")
	f.app.shared = true
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, notesSharedFolder) {
		t.Fatalf("%d %s", code, out)
	}
	f.app.shared, f.app.listErr = false, errors.New("fictional failure")
	if code, _, errOut := f.run("read"); code != exitFailed || !strings.Contains(errOut, "could not be listed") {
		t.Fatalf("%d %s", code, errOut)
	}
	f.app.listErr = nil
	lists := f.app.lists
	nameDevice(t, "example-other-mac")
	if code, _, errOut := f.run("read"); code != exitFailed || !strings.Contains(errOut, "only that one reads the folder") || f.app.lists != lists {
		t.Fatalf("%d %s", code, errOut)
	}
	notesOnAMac = func() bool { return false }
	if code, _, _ := f.run("read"); code != exitFailed || f.app.lists != lists {
		t.Fatalf("%d, %d listings", code, f.app.lists)
	}
	if len(f.app.textReads) != 0 || len(f.offers(t)) != 0 {
		t.Fatalf("reads %v", f.app.textReads)
	}
}

func TestNotesReadTriesANoteAgainWhenItsTextWasNotRead(t *testing.T) {
	f := newNotesFixture(t)
	f.on(t)
	f.app.put(fictionalNoteID, goalOfferT0.Add(-time.Hour), fictionalNoteGoal+"\nbuild it")
	text := f.app.texts[fictionalNoteID]
	f.app.texts[fictionalNoteID] = nil
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Not read or not recorded this time: 1.") || len(f.offers(t)) != 0 {
		t.Fatalf("%d %s", code, out)
	}
	f.app.texts[fictionalNoteID] = text
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Offered for a review: 1.") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestNotesGoalReviewStartsALoopFromANoteAndReadsItOnceMoreAtTheConfirmation(t *testing.T) {
	f := newNotesFixture(t)
	f.on(t)
	f.app.put(fictionalNoteID, goalOfferT0.Add(-3*time.Hour), fictionalNoteGoal+"\nbuild it")
	f.app.notes[0].Attachments = 2
	if code, out, errOut := f.run("read"); code != exitOK {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	*f.now = goalOfferT0.Add(time.Minute)
	code, out, errOut := f.review("yes")
	if code != exitOK || *f.starts != 1 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	for _, want := range []string{`From: notes, a note in the Notes folder "Looptender", last changed 3 hours ago, with 2 attached items that looptender does not open, on example-mac`,
		fictionalNoteGoal + "\n----- end -----", "Project\n  " + f.project} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	if got := strings.Join(f.app.textReads, " "); got != fictionalNoteID+" "+fictionalNoteID {
		t.Fatalf("text read of: %s", got)
	}
	offers := f.offers(t)
	if len(offers) != 1 || offers[0].State != goalinbox.Started {
		t.Fatalf("%+v", offers)
	}
	if rec := loadNotesLines(offers[0].StateDir); rec == nil || rec.NoteID != fictionalNoteID || rec.FolderID != "x-example://folder/1" || rec.Loop != f.name {
		t.Fatalf("where the loop's lines go: %+v", rec)
	}
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Offered for a review: 0.") || len(f.app.textReads) != 2 {
		t.Fatalf("%d, reads %v\n%s", code, f.app.textReads, out)
	}
}

func TestNotesGoalThatNoLongerStandsIsNotStarted(t *testing.T) {
	for name, c := range map[string]struct {
		after func(f notesFixture)
		typed string
		want  string
		state goalinbox.State
	}{
		"changed before the review": {func(f notesFixture) {
			f.app.put(fictionalNoteID, goalOfferT0.Add(30*time.Second), "Another fictional goal\nbuild it")
		}, "yes", "the goal changed after it was offered", goalinbox.Void},
		"removed before the review":    {func(f notesFixture) { f.app.notes = nil }, "yes", "the goal was removed after it was offered", goalinbox.Void},
		"turned off before the review": {func(f notesFixture) { f.run("off") }, "yes", "turned off on this device", goalinbox.Void},
		"shared before the review":     {func(f notesFixture) { f.app.notes[0].Shared = true }, "yes", "could not be read again", goalinbox.Offered},
		"Notes does not answer":        {func(f notesFixture) { f.app.listErr = errNotesNoAnswer }, "yes", "could not be read again", goalinbox.Offered},
		"changed while the review is open": {func(f notesFixture) {
			f.app.texts[fictionalNoteID] = []string{"Another fictional goal\nbuild it"}
		}, "yes", "Not started: the goal changed after it was offered", goalinbox.Void},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNotesFixture(t)
			f.on(t)
			f.app.put(fictionalNoteID, goalOfferT0.Add(-time.Hour), fictionalNoteGoal+"\nbuild it")
			if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Offered for a review: 1.") {
				t.Fatalf("%d %s", code, out)
			}
			*f.now = goalOfferT0.Add(time.Minute)
			c.after(f)
			_, out, errOut := f.review(c.typed)
			if !strings.Contains(out+errOut, c.want) || *f.starts != 0 {
				t.Fatalf("%d starts\n%s\n%s", *f.starts, out, errOut)
			}
			if offers := f.offers(t); len(offers) != 1 || offers[0].State != c.state {
				t.Fatalf("%+v", offers)
			}
		})
	}
}
