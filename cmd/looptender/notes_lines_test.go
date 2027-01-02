package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/notesource"
)

const fictionalNoteBody = "<div><b>Tidy the example site</b></div><div>Make the footer links of the fictional-note site work.</div><div>build it</div>"

type notesLinesFixture struct {
	notesFixture
	state string
	t     *testing.T
}

func newNotesLinesFixture(t *testing.T, body string) notesLinesFixture {
	t.Helper()
	f := notesLinesFixture{notesFixture: newNotesFixture(t)}
	f.on(t)
	f.app.put(fictionalNoteID, goalOfferT0.Add(-time.Hour), fictionalNoteGoal+"\nbuild it")
	f.app.bodies[fictionalNoteID] = body
	f.state = filepath.Join(f.root, "fictional-loop-state")
	if err := os.Mkdir(f.state, 0o700); err != nil {
		t.Fatal(err)
	}
	f.control(t, control.File{Enabled: true})
	notesGoalSource{}.ended(goalOfferEntry{Source: notesource.Source, Identity: fictionalNoteID, Device: "example-mac", State: goalinbox.Started, Loop: "example-from-a-note", StateDir: f.state})
	if loadNotesLines(f.state) == nil {
		t.Fatal("no record of where this loop's lines go")
	}
	return f
}

func (f notesLinesFixture) control(t *testing.T, c control.File) {
	t.Helper()
	if err := control.Save(f.state, c); err != nil {
		t.Fatal(err)
	}
}

func (f notesLinesFixture) check(after time.Duration) {
	refreshNotesLines(context.Background(), f.state, goalOfferT0.Add(after))
}

func TestNotesLinesAreAddedAtTheEndOfTheGoalNoteWhenTheStateChanges(t *testing.T) {
	f := newNotesLinesFixture(t, fictionalNoteBody)
	f.check(time.Minute)
	first, _ := notesource.StateLine("enabled", goalOfferT0.Add(time.Minute).Local())
	want := fictionalNoteBody + "<div><br></div><div>" + first + "</div>"
	if got := f.app.bodies[fictionalNoteID]; got != want {
		t.Fatalf("%q", got)
	}
	lists := f.app.lists
	f.check(2 * time.Minute)
	if f.app.lists != lists || f.app.sets != 1 {
		t.Fatalf("Notes was asked again with nothing new to write: %d listings, %d writes", f.app.lists-lists, f.app.sets)
	}
	f.app.bodies[fictionalNoteID] += "<div>A fictional line the person added</div>"
	f.app.notes[0].Modified = goalOfferT0.Add(3 * time.Minute)
	f.control(t, control.File{Enabled: true, AwaitingUser: true})
	f.check(4 * time.Minute)
	second, _ := notesource.StateLine("awaiting user", goalOfferT0.Add(4*time.Minute).Local())
	if got := f.app.bodies[fictionalNoteID]; got != want+"<div>A fictional line the person added</div><div>"+second+"</div>" {
		t.Fatalf("%q", got)
	}
	if rec := loadNotesLines(f.state); rec.Writes != 2 || rec.Last != "awaiting user" || rec.Stopped != "" || rec.OwnNoteID != "" || len(f.app.made) != 0 {
		t.Fatalf("%+v", rec)
	}
}

func TestNotesLinesGoToANoteOfLooptendersOwnWhenTheGoalNoteIsNotSafeToRewrite(t *testing.T) {
	for name, c := range map[string]struct {
		body  string
		facts func(n *notesource.Listed)
		why   string
	}{
		"an attachment": {fictionalNoteBody, func(n *notesource.Listed) { n.Attachments = 1 }, "has an attached item"},
		"a list":        {fictionalNoteBody + "<ul><li>one</li></ul>", nil, "has a list or a checklist"},
		"a link":        {fictionalNoteBody + `<div><a href="https://example.com">x</a></div>`, nil, "has a link"},
		"a table":       {fictionalNoteBody + "<table><tr><td>x</td></tr></table>", nil, "has a table"},
		"locked":        {fictionalNoteBody, func(n *notesource.Listed) { n.Locked = true }, "is locked"},
		"shared":        {fictionalNoteBody, func(n *notesource.Listed) { n.Shared = true }, "is shared"},
		"other format":  {fictionalNoteBody + "<blockquote>x</blockquote>", nil, "has formatting a program cannot write back safely"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNotesLinesFixture(t, c.body)
			if c.facts != nil {
				c.facts(&f.app.notes[0])
			}
			f.check(time.Minute)
			if f.app.bodies[fictionalNoteID] != c.body || f.app.sets != 0 {
				t.Fatalf("the goal note was written: %q", f.app.bodies[fictionalNoteID])
			}
			if len(f.app.made) != 1 || !strings.HasPrefix(f.app.made[0], "<div>Looptender: your goal note "+c.why+", so these lines are kept here and your note is left as it is.</div>") || !strings.Contains(f.app.made[0], "working on this.") {
				t.Fatalf("%q", f.app.made)
			}
			if c.facts != nil && len(f.app.bodyReads) != 0 {
				t.Errorf("the body was read: %v", f.app.bodyReads)
			}
			f.app.notes[0].Attachments, f.app.notes[0].Locked, f.app.notes[0].Shared = 0, false, false
			f.app.bodies[fictionalNoteID] = fictionalNoteBody
			f.control(t, control.File{Enabled: true, Paused: true})
			f.check(2 * time.Minute)
			if len(f.app.made) != 1 || f.app.bodies[fictionalNoteID] != fictionalNoteBody || !strings.HasSuffix(f.app.bodies["x-example://note/own"], ": paused.</div>") {
				t.Fatalf("made %d, own %q", len(f.app.made), f.app.bodies["x-example://note/own"])
			}
			*f.now = goalOfferT0.Add(time.Hour)
			reads := len(f.app.textReads)
			if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Looptender's own notes there, never read as goals: 1.") {
				t.Fatalf("%d %s", code, out)
			}
			for _, id := range f.app.textReads[reads:] {
				if id == "x-example://note/own" {
					t.Errorf("looptender's own note was read as a goal")
				}
			}
		})
	}
}

func TestNotesReadNeverOffersANoteThatBeginsAsLooptendersOwn(t *testing.T) {
	f := newNotesFixture(t)
	f.on(t)
	f.app.put("x-example://note/unrecorded", goalOfferT0.Add(-time.Hour), "Looptender: your goal note has a link, so these lines are kept here.\nbuild it")
	if code, out, _ := f.run("read"); code != exitOK || !strings.Contains(out, "Offered for a review: 0.") || !strings.Contains(out, "never read as goals: 1.") || len(f.offers(t)) != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := f.run("read"); code != exitOK || len(f.app.textReads) != 1 {
		t.Fatalf("%d %s, reads %v", code, out, f.app.textReads)
	}
}

func TestNotesLinesHoldWhenTheNoteChangedSinceItWasRead(t *testing.T) {
	f := newNotesLinesFixture(t, fictionalNoteBody)
	f.app.edited = true
	f.check(time.Minute)
	if f.app.bodies[fictionalNoteID] != fictionalNoteBody || f.app.sets != 1 {
		t.Fatalf("%q, %d writes", f.app.bodies[fictionalNoteID], f.app.sets)
	}
	if rec := loadNotesLines(f.state); rec.Writes != 0 || rec.Last != "" || rec.Stopped != "" {
		t.Fatalf("%+v", rec)
	}
	f.app.edited = false
	f.check(2 * time.Minute)
	if !strings.HasSuffix(f.app.bodies[fictionalNoteID], ": working on this.</div>") {
		t.Fatalf("%q", f.app.bodies[fictionalNoteID])
	}
}

func TestNotesLinesStopAfterAnOutcomeThatIsNotKnown(t *testing.T) {
	t.Run("a write", func(t *testing.T) {
		f := newNotesLinesFixture(t, fictionalNoteBody)
		f.app.setErr = errNotesNoAnswer
		f.check(time.Minute)
		f.app.setErr = nil
		lists := f.app.lists
		f.check(2 * time.Minute)
		if rec := loadNotesLines(f.state); rec.Stopped != notesStoppedWriteUnknown || f.app.sets != 1 || f.app.lists != lists {
			t.Fatalf("%+v, %d writes", rec, f.app.sets)
		}
	})
	t.Run("a new note", func(t *testing.T) {
		f := newNotesLinesFixture(t, fictionalNoteBody+"<ul><li>one</li></ul>")
		f.app.makeErr = errNotesNoAnswer
		f.check(time.Minute)
		f.app.makeErr = nil
		f.check(2 * time.Minute)
		if rec := loadNotesLines(f.state); rec.Stopped != notesStoppedNoteUnknown || len(f.app.made) != 1 || rec.OwnNoteID != "" {
			t.Fatalf("%+v, %d made", rec, len(f.app.made))
		}
	})
	t.Run("the goal note is gone", func(t *testing.T) {
		f := newNotesLinesFixture(t, fictionalNoteBody)
		f.app.notes = nil
		f.check(time.Minute)
		if rec := loadNotesLines(f.state); rec.Stopped != notesStoppedGoalGone || len(f.app.made) != 0 || f.app.sets != 0 {
			t.Fatalf("%+v", rec)
		}
	})
	t.Run("looptender's own note got an attachment", func(t *testing.T) {
		f := newNotesLinesFixture(t, fictionalNoteBody+"<ul><li>one</li></ul>")
		f.check(time.Minute)
		f.app.notes[1].Attachments = 1
		f.control(t, control.File{Enabled: true, Paused: true})
		f.check(2 * time.Minute)
		if rec := loadNotesLines(f.state); rec.Stopped != notesStoppedOwnNote || len(f.app.made) != 1 || f.app.sets != 0 {
			t.Fatalf("%+v", rec)
		}
	})
}

func TestNotesLinesAreNotWrittenWhenNotesIsNotToBeAsked(t *testing.T) {
	for name, before := range map[string]func(f notesLinesFixture){
		"the source is off":     func(f notesLinesFixture) { f.run("off") },
		"another device":        func(f notesLinesFixture) { nameDevice(f.t, "example-other-mac") },
		"not a Mac":             func(f notesLinesFixture) { notesOnAMac = func() bool { return false } },
		"a state with no line":  func(f notesLinesFixture) { f.control(f.t, control.File{}) },
		"no record for a loop":  func(f notesLinesFixture) { os.Remove(notesLinesPath(f.state)) },
		"the folder is shared":  func(f notesLinesFixture) { f.app.shared = true },
		"Notes does not answer": func(f notesLinesFixture) { f.app.listErr = errNotesNoAnswer },
	} {
		t.Run(name, func(t *testing.T) {
			f := newNotesLinesFixture(t, fictionalNoteBody)
			f.t = t
			before(f)
			f.check(time.Minute)
			if f.app.bodies[fictionalNoteID] != fictionalNoteBody || f.app.sets != 0 || len(f.app.made) != 0 || len(f.app.bodyReads) != 0 {
				t.Fatalf("Notes was read or written: %+v", f.app)
			}
			if rec := loadNotesLines(f.state); rec != nil && (rec.Stopped != "" || rec.Writes != 0) {
				t.Fatalf("%+v", rec)
			}
		})
	}
}

func TestNotesGoalEndedRecordsNothingUnlessALoopStarted(t *testing.T) {
	f := newNotesFixture(t)
	f.on(t)
	dir := filepath.Join(f.root, "fictional-loop-state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, state := range []goalinbox.State{goalinbox.Declined, goalinbox.Void, goalinbox.Expired, goalinbox.Unknown, goalinbox.Failed} {
		notesGoalSource{}.ended(goalOfferEntry{Source: notesource.Source, Identity: fictionalNoteID, Device: "example-mac", State: state, Loop: "example-from-a-note", StateDir: dir})
	}
	notesGoalSource{}.ended(goalOfferEntry{Source: notesource.Source, Identity: fictionalNoteID, Device: "example-other-mac", State: goalinbox.Started, Loop: "example-from-a-note", StateDir: dir})
	if loadNotesLines(dir) != nil {
		t.Fatal("a record was written")
	}
}

func TestNotesLinesNeverOverwriteWhatWasTypedBetweenTheReadAndTheWrite(t *testing.T) {
	f := newNotesLinesFixture(t, fictionalNoteBody)
	typed := fictionalNoteBody + "<div>A fictional line typed just now</div>"
	f.app.afterBody = func() {
		f.app.bodies[fictionalNoteID] = typed
		f.app.notes[0].Modified = goalOfferT0.Add(30 * time.Second)
		f.app.afterBody = nil
	}
	f.check(time.Minute)
	if f.app.bodies[fictionalNoteID] != typed || f.app.sets != 1 {
		t.Fatalf("%q, %d writes", f.app.bodies[fictionalNoteID], f.app.sets)
	}
	if rec := loadNotesLines(f.state); rec.Writes != 0 || rec.Stopped != "" {
		t.Fatalf("%+v", rec)
	}
	f.check(2 * time.Minute)
	line, _ := notesource.StateLine("enabled", goalOfferT0.Add(2*time.Minute).Local())
	if got := f.app.bodies[fictionalNoteID]; got != typed+"<div><br></div><div>"+line+"</div>" {
		t.Fatalf("%q", got)
	}
}

func TestNotesStatusSaysWhereALoopsLinesGoAndWhyTheyStopped(t *testing.T) {
	for name, c := range map[string]struct {
		rec  *notesLinesRecord
		want string
	}{
		"no record":      {nil, "Lines for loop example-from-a-note: no lines are written for it."},
		"none yet":       {&notesLinesRecord{}, "none written yet."},
		"in the note":    {&notesLinesRecord{Writes: 3}, "3 written in your note."},
		"in its own":     {&notesLinesRecord{Writes: 2, OwnNoteID: "x-example://note/own", OwnReason: notesource.RefusedLink}, "2 written in a note of looptender's own, because the goal note has a link."},
		"write unknown":  {&notesLinesRecord{Writes: 1, Stopped: notesStoppedWriteUnknown}, "1 written in your note; stopped: Notes did not confirm a write"},
		"note unknown":   {&notesLinesRecord{Stopped: notesStoppedNoteUnknown}, "stopped: Notes did not confirm the note looptender tried to create"},
		"goal note gone": {&notesLinesRecord{Stopped: notesStoppedGoalGone}, "stopped: the goal note is no longer in the folder."},
		"own unsafe":     {&notesLinesRecord{Writes: 4, OwnNoteID: "x-example://note/own", Stopped: notesStoppedOwnNote}, "stopped: looptender's own note can no longer be written safely"},
		"full":           {&notesLinesRecord{Writes: notesource.MaxWrites}, "stopped: that is the most looptender writes for one loop."},
		"unknown reason": {&notesLinesRecord{Stopped: "a-fictional-reason"}, "0 written in your note; stopped."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNotesFixture(t)
			f.on(t)
			f.app.put(fictionalNoteID, goalOfferT0.Add(-time.Hour), fictionalNoteGoal+"\nbuild it")
			if code, out, errOut := f.run("read"); code != exitOK {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			*f.now = goalOfferT0.Add(time.Minute)
			if code, out, errOut := f.review("yes"); code != exitOK {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			state := f.offers(t)[0].StateDir
			if c.rec == nil {
				os.Remove(notesLinesPath(state))
			} else {
				c.rec.Version, c.rec.Loop, c.rec.FolderID, c.rec.NoteID = 1, f.name, "x-example://folder/1", fictionalNoteID
				if err := saveNotesLines(state, *c.rec); err != nil {
					t.Fatal(err)
				}
			}
			code, out, _ := f.run("status")
			if code != exitOK || !strings.Contains(out, "Lines for loop "+f.name+": ") || !strings.Contains(out, c.want) {
				t.Fatalf("%d\n%s", code, out)
			}
			if strings.Contains(out, "x-example") {
				t.Errorf("status shows a note's id\n%s", out)
			}
		})
	}
}
