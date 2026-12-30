package sessionpipe

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testsessionpipe"
)

func TestRealProgramTierZeroFileReadsAsEachState(t *testing.T) {
	lab := testsessionpipe.Start(t)
	dir := t.TempDir()
	a := New(config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile}, dir)
	prompt := map[string]any{"prompt": testsessionpipe.Prompt, "permission_mode": "default"}
	steps := []struct {
		name      string
		event     string
		extra     map[string]any
		eventType string
		count     int
		want      decide.Observation
	}{
		{"started", "SessionStart", map[string]any{"source": "startup", "model": "example-model"}, "session.started", 1,
			decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}},
		{"working", "UserPromptSubmit", prompt, "turn.started", 1,
			decide.Observation{State: decide.Active, ErrorClass: decide.ErrNone}},
		{"waiting on a person", "Notification", map[string]any{"notification_type": "permission_prompt", "message": "Fictional permission request"}, "attention.needed", 1,
			decide.Observation{State: decide.Active, AwaitingInput: true, ErrorClass: decide.ErrNone}},
		{"between turns", "Stop", map[string]any{"stop_hook_active": false, "last_assistant_message": "Fictional answer."}, "turn.ended", 1,
			decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}},
		{"working again", "UserPromptSubmit", prompt, "turn.started", 2,
			decide.Observation{State: decide.Active, ErrorClass: decide.ErrNone}},
		{"errored", "StopFailure", map[string]any{"error": "rate_limit", "error_details": "fictional"}, "turn.ended", 2,
			decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}},
		{"ended", "SessionEnd", map[string]any{"reason": "other"}, "session.ended", 1,
			decide.Observation{State: decide.Idle, Gone: true, ErrorClass: decide.ErrNone}},
	}
	for _, step := range steps {
		lab.Step(step.event, step.extra, step.eventType, step.count)
		got, err := a.Observe(t.Context())
		if err != nil {
			t.Fatalf("%s: sessionpipe %s: %v", step.name, lab.Version, err)
		}
		if got.State != step.want.State || got.AwaitingInput != step.want.AwaitingInput || got.Gone != step.want.Gone || got.ErrorClass != step.want.ErrorClass {
			t.Fatalf("%s: sessionpipe %s read as state %q awaiting %v gone %v class %q, want state %q awaiting %v gone %v class %q",
				step.name, lab.Version, got.State, got.AwaitingInput, got.Gone, got.ErrorClass,
				step.want.State, step.want.AwaitingInput, step.want.Gone, step.want.ErrorClass)
		}
	}
	record, err := os.ReadFile(filepath.Join(dir, ReadStateFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{testsessionpipe.Folder, "Fictional", "example-model", "example-machine"} {
		if strings.Contains(string(record), private) {
			t.Errorf("the reader's record keeps %q from sessionpipe %s's file", private, lab.Version)
		}
	}
}

func TestRealProgramRefusesAWakeWithNoService(t *testing.T) {
	lab := testsessionpipe.Start(t)
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
	dir := t.TempDir()
	a := New(config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Send: config.SessionpipeSendWakeOnly, CLI: lab.Program}, dir)
	a.ackWindow = time.Minute
	err := a.Send(t.Context(), "Fictional wake text", adapter.ModeAuto)
	var refused adapter.ErrNotStarted
	if !errors.As(err, &refused) || !strings.Contains(refused.Reason, "(no_daemon)") {
		t.Fatalf("a wake through sessionpipe %s with no service ended as %v, want a refusal with code no_daemon", lab.Version, err)
	}
	rec, ok := a.loadAsk()
	if !ok || rec.Outcome != "refused" || rec.Code != "no_daemon" {
		t.Fatalf("the wake record is %+v (read %v), want refused with code no_daemon", rec, ok)
	}
	held, outcome, code, _ := WakeHold(dir, config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Send: config.SessionpipeSendWakeOnly}, time.Now(), time.Hour)
	if !held || outcome != "refused" || code != "no_daemon" {
		t.Errorf("after the refusal the next wake is held %v (%s, %s), want held as refused, no_daemon", held, outcome, code)
	}
}

func TestRealProgramDeliversAWakeToAStandInAgent(t *testing.T) {
	standIn := testsessionpipe.BuildStandIn(t)
	lab := testsessionpipe.StartFor(t, testsessionpipe.StandInHarness, testsessionpipe.SessionID)
	if !lab.ServiceAllowed() {
		if os.Getenv(testsessionpipe.RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is not, so a wake delivered through sessionpipe's control service was not checked", testsessionpipe.RequiredEnv, testsessionpipe.ServiceEnv)
		}
		t.Skipf("set %s to run sessionpipe's control service in the scratch home and deliver a wake through it", testsessionpipe.ServiceEnv)
	}
	standIn.Join(lab)
	lab.Run("ask", "on", "--no-service")
	lab.StartService()
	target := config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Send: config.SessionpipeSendWakeOnly, CLI: lab.Program}
	const wake = "Fictional wake: continue the example task"

	standIn.LastWritten(time.Now())
	inUse := t.TempDir()
	b := New(target, inUse)
	b.ackWindow = time.Minute
	err := b.Send(t.Context(), wake, adapter.ModeAuto)
	var refused adapter.ErrNotStarted
	if !errors.As(err, &refused) || !strings.Contains(refused.Reason, "(harness)") {
		t.Fatalf("a wake through sessionpipe %s to a session written to a moment ago ended as %v, want a refusal with code harness", lab.Version, err)
	}
	if rec, ok := b.loadAsk(); !ok || rec.Outcome != "refused" || rec.Code != "harness" {
		t.Errorf("the refused wake's record is %+v (read %v), want refused with code harness", rec, ok)
	}
	if again := standIn.Received(); len(again) != 0 {
		t.Errorf("the stand-in agent ran %d turns, want the refused wake to start none", len(again))
	}
	if held, outcome, code, _ := WakeHold(inUse, target, time.Now(), time.Hour); !held || outcome != "refused" || code != "harness" {
		t.Errorf("after the refusal the next wake is held %v (%s, %s), want held as refused, harness", held, outcome, code)
	}

	standIn.LastWritten(time.Now().Add(-time.Hour))
	dir := t.TempDir()
	a := New(target, dir)
	a.ackWindow = time.Minute
	if err := a.Send(t.Context(), wake, adapter.ModeAuto); err != nil {
		t.Fatalf("a wake through sessionpipe %s to an idle stand-in session ended as %v, want it delivered", lab.Version, err)
	}
	got := standIn.Received()
	if len(got) != 1 || got[0].Thread != lab.ID || !strings.HasPrefix(got[0].Prompt, wake) {
		t.Fatalf("the stand-in agent received %+v, want one turn for session %s that starts with the wake text", got, lab.ID)
	}
	if rec, ok := a.loadAsk(); !ok || rec.Outcome != "answered" || rec.Code != "" {
		t.Errorf("the delivered wake's record is %+v (read %v), want answered with no code", rec, ok)
	}
	if held, outcome, code, _ := WakeHold(dir, target, time.Now(), time.Hour); held {
		t.Errorf("after a delivered wake the next one is held (%s, %s), want it not held", outcome, code)
	}
}

func TestRealProgramAnswersAWakeFromACopy(t *testing.T) {
	standIn := testsessionpipe.BuildClaudeCodeStandIn(t)
	lab := testsessionpipe.StartFor(t, testsessionpipe.Harness, testsessionpipe.SessionID)
	if !lab.ServiceAllowed() {
		if os.Getenv(testsessionpipe.RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is not, so a wake answered by a copy through sessionpipe's control service was not checked", testsessionpipe.RequiredEnv, testsessionpipe.ServiceEnv)
		}
		t.Skipf("set %s to run sessionpipe's control service in the scratch home and have it answer a wake from a copy", testsessionpipe.ServiceEnv)
	}
	standIn.Join(lab)
	lab.Run("ask", "on", "--no-service")
	lab.StartService()
	target := config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Send: config.SessionpipeSendWakeOnly, CLI: lab.Program}
	const wake = "Fictional wake: continue the example task"
	forked := func(r testsessionpipe.Received) bool {
		for _, arg := range r.Args {
			if arg == "--fork-session" {
				return true
			}
		}
		return false
	}

	inPlace := t.TempDir()
	a := New(target, inPlace)
	a.ackWindow = time.Minute
	if err := a.Send(t.Context(), wake, adapter.ModeAuto); err != nil {
		t.Fatalf("a wake through sessionpipe %s to a session nothing holds ended as %v, want it delivered", lab.Version, err)
	}
	got := standIn.Received()
	if len(got) != 1 || got[0].Thread != lab.ID || forked(got[0]) || !strings.HasPrefix(got[0].Prompt, wake) {
		t.Fatalf("the stand-in agent received %+v, want one turn resumed in session %s itself that starts with the wake text", got, lab.ID)
	}
	if rec, ok := a.loadAsk(); !ok || rec.Outcome != "answered" {
		t.Errorf("the record of a wake the session itself answered is %+v (read %v), want answered", rec, ok)
	}
	if held, outcome, _, _ := WakeHold(inPlace, target, time.Now(), time.Hour); held {
		t.Errorf("after a wake the session itself answered the next one is held (%s), want it not held", outcome)
	}

	standIn.OpenInAWindow(lab)
	dir := t.TempDir()
	b := New(target, dir)
	b.ackWindow = time.Minute
	if err := b.Send(t.Context(), wake, adapter.ModeAuto); err != nil {
		t.Fatalf("a wake through sessionpipe %s to an idle session a live process holds ended as %v, want it answered by a copy", lab.Version, err)
	}
	got = standIn.Received()
	if len(got) != 2 || got[1].Thread != lab.ID || !forked(got[1]) || !strings.HasPrefix(got[1].Prompt, wake) {
		t.Fatalf("the stand-in agent received %+v, want a second turn that copies session %s and starts with the wake text", got, lab.ID)
	}
	rec, ok := b.loadAsk()
	if !ok || rec.Outcome != outcomeCopy || rec.Code != "" || rec.EndedAt.IsZero() {
		t.Fatalf("the record of a wake sessionpipe %s answered from a copy is %+v (read %v), want answered by a copy", lab.Version, rec, ok)
	}
	record, err := os.ReadFile(b.askPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{testsessionpipe.StandInCopyID, "Fictional"} {
		if strings.Contains(string(record), private) {
			t.Errorf("the wake record keeps %q from sessionpipe %s's result: %s", private, lab.Version, record)
		}
	}
	held, outcome, code, until := WakeHold(dir, target, time.Now().Add(72*time.Hour), time.Hour)
	if !held || outcome != WakeAnsweredByCopy || code != "" || !until.IsZero() {
		t.Errorf("three days after a copy answered, the next wake is held %v (%s, %s, until %s), want held as answered by a copy with no time", held, outcome, code, until)
	}
	if err := ReleaseCopyHold(dir); err != nil {
		t.Fatal(err)
	}
	if held, outcome, _, _ := WakeHold(dir, target, time.Now(), time.Hour); held {
		t.Errorf("after a release the next wake is still held (%s)", outcome)
	}
	if again := standIn.Received(); len(again) != 2 {
		t.Errorf("the stand-in agent ran %d turns, want the two wakes and nothing sent to the copy", len(again))
	}
}
