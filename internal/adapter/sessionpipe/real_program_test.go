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

func TestRealProgramAskedSessionCountsAsChildWork(t *testing.T) {
	lab := testsessionpipe.Start(t)
	dir := t.TempDir()
	a := New(config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Children: config.SessionpipeChildrenObserved}, dir)
	unread := New(config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile}, t.TempDir())
	prompt := map[string]any{"prompt": testsessionpipe.Prompt, "permission_mode": "default"}
	stop := map[string]any{"stop_hook_active": false, "last_assistant_message": "Fictional answer."}
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
	lab.Step("UserPromptSubmit", prompt, "turn.started", 1)
	lab.Step("Stop", stop, "turn.ended", 1)
	steps := []struct {
		name      string
		event     string
		extra     map[string]any
		eventType string
		working   int
	}{
		{"an asked session starts", "SessionStart", map[string]any{"source": "startup"}, "session.started", 0},
		{"it works", "UserPromptSubmit", prompt, "turn.started", 1},
		{"it waits on a person", "Notification", map[string]any{"notification_type": "permission_prompt", "message": "Fictional permission request"}, "attention.needed", 1},
		{"it answers", "Stop", stop, "turn.ended", 0},
		{"it works again", "UserPromptSubmit", prompt, "turn.started", 1},
		{"it ends", "SessionEnd", map[string]any{"reason": "other"}, "session.ended", 0},
	}
	seen := map[string]int{}
	for _, step := range steps {
		seen[step.eventType]++
		lab.HookFor(testsessionpipe.AskedID, lab.Session, step.event, step.extra)
		lab.WaitForSession(testsessionpipe.AskedID, step.eventType, seen[step.eventType])
		got, err := a.Observe(t.Context())
		if err != nil {
			t.Fatalf("%s: sessionpipe %s: %v", step.name, lab.Version, err)
		}
		if got.State != decide.Idle || got.ActiveChildren != step.working || got.ChildrenUnverified {
			t.Fatalf("%s: sessionpipe %s read as state %q with %d working children, unverified %v; want idle with %d, verified",
				step.name, lab.Version, got.State, got.ActiveChildren, got.ChildrenUnverified, step.working)
		}
		plain, err := unread.Observe(t.Context())
		if err != nil || plain.State != decide.Idle || plain.ActiveChildren != 0 || plain.ChildrenUnverified {
			t.Fatalf("%s: without sessionpipe.children the same file read as %+v (%v), want idle with no child work", step.name, plain, err)
		}
	}
	record, err := os.ReadFile(filepath.Join(dir, ReadStateFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{testsessionpipe.AskedID, testsessionpipe.SessionID, testsessionpipe.Folder, "Fictional", "example-machine"} {
		if strings.Contains(string(record), private) {
			t.Errorf("the reader's record keeps %q from sessionpipe %s's file", private, lab.Version)
		}
	}
}
