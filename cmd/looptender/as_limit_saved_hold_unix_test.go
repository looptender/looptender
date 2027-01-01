//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/state"
)

func stoppedOutsideWithAQuestion(t *testing.T) (*runningTurn, string) {
	t.Helper()
	r := quietLoop(t)
	asPerson(t)
	withReplyChain(t, false)
	question := askUnknownError(t, r.dir, "").Question.ID
	stoppedOutside(t, r)
	return r, question
}

func stillHeldWithItsQuestion(t *testing.T, r *runningTurn, question string) {
	t.Helper()
	if a, err := state.LoadLimitAnswer(r.dir); a != nil || err != nil {
		t.Errorf("an answer stayed: %+v %v", a, err)
	}
	if c := loadControl(t, r.dir); !c.AwaitingUser || c.Question == nil || c.Question.ID != question {
		t.Errorf("the question ended: %+v", c)
	}
	if _, text := r.stop("status"); !strings.Contains(text, "stop requested") {
		t.Errorf("not stopped: %s", text)
	}
}

func answeredAndResumed(t *testing.T, r *runningTurn, question string) {
	t.Helper()
	if a, err := state.LoadLimitAnswer(r.dir); err != nil || a == nil || a.Question != question {
		t.Errorf("%+v %v", a, err)
	}
	if c := loadControl(t, r.dir); c.AwaitingUser || c.Stop || c.Question != nil {
		t.Errorf("%+v", c)
	}
	before := startsOf(t, r)
	if code, text := r.stop("tick"); strings.Contains(text, "stop requested") {
		t.Errorf("still held: %d %s", code, text)
	}
	if c := loadControl(t, r.dir); c.Stop {
		t.Errorf("held again after %d starts: %+v", before, c)
	}
}

func TestAnAnswerEndsAStopSavedOutsideTheControls(t *testing.T) {
	t.Run("command", func(t *testing.T) {
		r, question := stoppedOutsideWithAQuestion(t)
		code, text := r.stop("resume", "--as-limit", question)
		if code != exitOK || !strings.Contains(text, "This resume ends the stop") || !strings.Contains(text, "as a usage limit, once") {
			t.Fatalf("%d %s", code, text)
		}
		answeredAndResumed(t, r, question)
	})
	t.Run("Studio", func(t *testing.T) {
		r, question := stoppedOutsideWithAQuestion(t)
		c, key := r.studio(t), dockKey(registeredID(t, r.reg))
		prep := c.prepareAnswering("example-session", key, "resume", true, question)
		if prep.Preview == nil {
			t.Fatalf("%+v", prep.Result)
		}
		if said := strings.Join(reviewTexts(prep.Preview.Lines), "\n"); !strings.Contains(said, "This resume ends the stop") {
			t.Errorf("the review does not name the stop: %s", said)
		}
		done := c.confirm("example-session", key, "resume", prep.Preview.Form, holdOptions{})
		if done.Result == nil || done.Result.Outcome != "done" {
			t.Fatalf("%+v", done.Result)
		}
		answeredAndResumed(t, r, question)
	})
}

func TestAnAnswerIsDroppedWhenTheEndOfASavedStopCannotBeWritten(t *testing.T) {
	block := func(t *testing.T, r *runningTurn) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(r.dir, holdNotesName, "example"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("command", func(t *testing.T) {
		r, question := stoppedOutsideWithAQuestion(t)
		block(t, r)
		if code, text := r.stop("resume", "--as-limit", question); code == exitOK {
			t.Fatal(text)
		}
		stillHeldWithItsQuestion(t, r, question)
	})
	t.Run("Studio", func(t *testing.T) {
		r, question := stoppedOutsideWithAQuestion(t)
		c, key := r.studio(t), dockKey(registeredID(t, r.reg))
		prep := c.prepareAnswering("example-session", key, "resume", true, question)
		if prep.Preview == nil {
			t.Fatalf("%+v", prep.Result)
		}
		block(t, r)
		done := c.confirm("example-session", key, "resume", prep.Preview.Form, holdOptions{})
		if done.Result == nil || done.Result.Outcome == "done" {
			t.Fatalf("%+v", done.Result)
		}
		stillHeldWithItsQuestion(t, r, question)
	})
}
