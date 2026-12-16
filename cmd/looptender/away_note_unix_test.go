//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
)

func (f *awayFixture) askUrgent(t *testing.T, text string) (int, string, string) {
	t.Helper()
	path := filepath.Join(f.dir, "note.txt")
	write(t, path, text, 0o600)
	return f.cmd("away", "ask", "--urgent", "--question-file", path, "-c", f.cfg)
}

func urgentNotes(tg *awayTelegramStandIn) []string {
	var out []string
	for _, s := range tg.texts() {
		if strings.Contains(s, "urgent question") {
			out = append(out, s)
		}
	}
	return out
}

func TestAnUrgentQuestionSendsOneFixedLineWithinItsCaps(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	tg := pairAwayTelegram(t, f)
	enableAwayLoop(t, f.stateDir, nil)
	f.afk(t, "--level", "routine", "--for", "8h")
	question := filepath.Join(f.dir, "note.txt")
	before := fileTree(t, f.dir, f.awayDir, question)
	at := func(d time.Duration) { awayNow = func() time.Time { return awayT0.Add(d) } }
	steps := []struct {
		at   time.Duration
		text string
		want string
		sent int
	}{
		{time.Minute, exampleQuestion, "a note went to the person's phone", 1},
		{2 * time.Minute, exampleQuestion, "no new note: the same question was already queued", 1},
		{3 * time.Minute, "Is the fictional banner ready?", "sent one within the hour", 1},
		{62 * time.Minute, "Is the fictional footer ready?", "a note went to the person's phone", 2},
		{123 * time.Minute, "Is the fictional header ready?", "a note went to the person's phone", 3},
		{184 * time.Minute, "Is the fictional menu ready?", "a note went to the person's phone", 4},
		{245 * time.Minute, "Is the fictional sidebar ready?", "has sent its 4 notes for this absence", 4},
	}
	for i, s := range steps {
		at(s.at)
		code, out, errs := f.askUrgent(t, s.text)
		if code != exitOK || !strings.Contains(out, s.want) || len(urgentNotes(tg)) != s.sent {
			t.Fatalf("step %d = %d %q %s, %d notes", i, code, out, errs, len(urgentNotes(tg)))
		}
	}
	notes := urgentNotes(tg)
	if !strings.Contains(notes[0], "Away mode (Routine): a loop has an urgent question · 1 waiting") || !strings.Contains(notes[3], "· 5 waiting") {
		t.Fatalf("notes = %q", notes)
	}
	for _, n := range notes {
		for _, leak := range []string{"teal", "fictional", "banner", f.record(t).ID, "example-loop", "example-app"} {
			if strings.Contains(n, leak) {
				t.Fatalf("a note carries %q: %q", leak, n)
			}
		}
	}
	if after := fileTree(t, f.dir, f.awayDir, question); after != before {
		t.Fatal("an urgent question changed a file outside the away folder")
	}
	r := f.record(t)
	if n, loops := r.NotesSent(); n != 4 || loops != 1 || r.Digest == nil || r.Digest.Held != 2 {
		t.Fatalf("notes %d from %d, digest %+v", n, loops, r.Digest)
	}
	if q, _ := away.Questions(f.awayDir, r.ID); len(q) != 6 {
		t.Fatalf("%d questions queued, want every one", len(q))
	}
	if _, out, _ := f.cmd("away", "status"); !strings.Contains(out, "urgent notes: 4 from 1 loop") {
		t.Fatalf("status:\n%s", out)
	}
}

func TestAnUrgentQuestionSendsNothingWhenItMayNot(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, f *awayFixture, tg *awayTelegramStandIn)
		want  string
	}{
		{"stopped", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, func(c *control.File) { c.Stop = true })
		}, "no note: this loop is stopped, paused, held"},
		{"paused", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, func(c *control.File) { c.Paused = true })
		}, "no note: this loop is stopped, paused, held"},
		{"held after a refusal", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, func(c *control.File) {
				c.AwaitingUser, c.Question = true, &control.Question{Kind: control.QuestionRefused}
			})
		}, "no note: this loop is stopped, paused, held"},
		{"waiting for a person", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, func(c *control.File) { c.AwaitingUser = true })
		}, "no note: this loop is stopped, paused, held"},
		{"complete", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, func(c *control.File) { c.Completed = true })
		}, "no note: this loop is stopped, paused, held, complete or not enabled"},
		{"not enabled", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, func(c *control.File) { c.Enabled = false })
		}, "no note: this loop is stopped, paused, held, complete or not enabled"},
		{"unreadable controls", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, nil)
			write(t, filepath.Join(f.stateDir, control.FileName), "{", 0o600)
		}, "no note: this loop's controls could not be read"},
		{"a lane", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, nil)
			t.Setenv(nativelane.EnvLaneID, "lane-example")
		}, "no note: a lane asks its coordinator"},
		{"inside the reserve", func(t *testing.T, f *awayFixture, _ *awayTelegramStandIn) {
			enableAwayLoop(t, f.stateDir, nil)
			f.change(t, func(cur *away.Record) (away.Record, error) {
				next := *cur
				next.Forwards = &away.Forwards{Sent: away.MaxForwards - away.UrgentReserve}
				next.Generation = cur.Generation + 1
				return next, nil
			})
		}, "the Telegram limit for this absence or this minute is reached"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			tg := pairAwayTelegram(t, f)
			f.afk(t, "--level", "routine", "--for", "8h")
			c.setup(t, f, tg)
			ctl, _ := control.Load(f.stateDir)
			code, out, errs := f.askUrgent(t, exampleQuestion)
			if code != exitOK || !strings.Contains(out, c.want) || len(urgentNotes(tg)) != 0 {
				t.Fatalf("ask = %d %q %s, %d notes", code, out, errs, len(urgentNotes(tg)))
			}
			if after, _ := control.Load(f.stateDir); after.UpdatedAt != ctl.UpdatedAt || after.Stop != ctl.Stop || after.Paused != ctl.Paused || after.AwaitingUser != ctl.AwaitingUser {
				t.Fatal("an urgent question changed the loop's controls")
			}
			if q, _ := away.Questions(f.awayDir, f.record(t).ID); len(q) != 1 {
				t.Fatalf("the question was not queued: %d", len(q))
			}
		})
	}
}

func TestAnUrgentQuestionWithoutTelegramOrAfterAFailedSend(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	enableAwayLoop(t, f.stateDir, nil)
	f.afk(t, "--level", "routine", "--for", "8h")
	if code, out, errs := f.askUrgent(t, exampleQuestion); code != exitOK || !strings.Contains(out, "no note: Telegram is not paired") {
		t.Fatalf("unpaired = %d %q %s", code, out, errs)
	}
	tg := pairAwayTelegram(t, f)
	tg.mu.Lock()
	tg.fail = true
	tg.mu.Unlock()
	ctl, _ := control.Load(f.stateDir)
	if code, out, errs := f.askUrgent(t, "Is the fictional banner ready?"); code != exitOK || !strings.Contains(out, "Telegram did not confirm the note; it is not sent again") {
		t.Fatalf("failed send = %d %q %s", code, out, errs)
	}
	if after, _ := control.Load(f.stateDir); after.UpdatedAt != ctl.UpdatedAt || after.AwaitingUser {
		t.Fatal("a failed note changed the loop's controls")
	}
	if n, _ := f.record(t).ForwardsFailed(); n != 1 {
		t.Fatalf("unconfirmed notices = %d", n)
	}
	tg.mu.Lock()
	tg.fail = false
	tg.mu.Unlock()
	awayNow = func() time.Time { return awayT0.Add(10 * time.Minute) }
	if code, out, _ := f.askUrgent(t, "Is the fictional footer ready?"); code != exitOK || !strings.Contains(out, "sent one within the hour") || len(urgentNotes(tg)) != 0 {
		t.Fatalf("after a failed send = %d %q", code, out)
	}
	if code, out, _ := f.ask(t, "Is the fictional header ready?"); code != exitOK || strings.Contains(out, "note") || len(urgentNotes(tg)) != 0 {
		t.Fatalf("an ordinary question = %d %q", code, out)
	}
}

func TestAnUrgentNoteIsClaimedOnlyForTheAbsenceThatQueuedIt(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	tg := pairAwayTelegram(t, f)
	enableAwayLoop(t, f.stateDir, nil)
	f.afk(t, "--level", "routine", "--for", "2h")
	cfg := f.loadConfig(t, f.cfg)
	id := f.record(t).ID
	if got := awayUrgentNote(context.Background(), cfg, "aw-0000", false); got != awayNoteEnded {
		t.Fatalf("another absence's note = %q", got)
	}
	awayNow = func() time.Time { return awayT0.Add(3 * time.Hour) }
	if r := f.record(t); !r.Active() {
		t.Fatal("the absence was finished, want it only lapsed")
	}
	if got := awayUrgentNote(context.Background(), cfg, id, false); got != awayNoteEnded {
		t.Fatalf("a lapsed absence's note = %q", got)
	}
	awayNow = func() time.Time { return awayT0.Add(time.Minute) }
	if got := awayUrgentNote(context.Background(), cfg, id, false); got != awayNoteSent {
		t.Fatalf("the absence's own note = %q", got)
	}
	if n := len(urgentNotes(tg)); n != 1 {
		t.Fatalf("%d notes sent, want only the absence's own", n)
	}
}

func TestAnUrgentNoteThatCannotBeCountedIsNotSentOrCalledSent(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	tg := pairAwayTelegram(t, f)
	enableAwayLoop(t, f.stateDir, nil)
	f.afk(t, "--level", "routine", "--for", "2h")
	id := f.record(t).ID
	history := filepath.Join(f.awayDir, away.HistoryName)
	if err := os.RemoveAll(history); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(history, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := f.askUrgent(t, exampleQuestion); code != exitOK || !strings.Contains(out, "no note: the note could not be counted, so it was not sent") {
		t.Fatalf("ask = %d %q %s", code, out, errs)
	}
	if n, _ := away.Unrecorded(f.awayDir, id); n != 0 || len(urgentNotes(tg)) != 0 {
		t.Fatalf("unrecorded %d, %d notes: a note that was not sent is counted as sent", n, len(urgentNotes(tg)))
	}
}
