package sessionpipe

import (
	"context"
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
		t.Fatalf("a wake through sessionpipe %s with no service ended as %v, want none sent, with code no_daemon", lab.Version, err)
	}
	if rec, ok := a.loadAsk(); !ok || rec.Outcome != WakeNotSent || rec.Code != CodeNoDaemon {
		t.Fatalf("the wake record is %+v (read %v), want not sent with code no_daemon", rec, ok)
	}
	a.listens = func(context.Context) string { return "" }
	if err = a.Send(t.Context(), "Fictional wake text", adapter.ModeAuto); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "(no_daemon)") {
		t.Fatalf("an ask through sessionpipe %s with no service ended as %v, want a refusal with code no_daemon", lab.Version, err)
	}
	rec, ok := a.loadAsk()
	if !ok || rec.Outcome != "refused" || rec.Code != "no_daemon" {
		t.Fatalf("the ask's record is %+v (read %v), want refused with code no_daemon", rec, ok)
	}
	held, outcome, code, _ := WakeHold(dir, config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Send: config.SessionpipeSendWakeOnly}, time.Now(), time.Hour)
	if !held || outcome != "refused" || code != "no_daemon" {
		t.Errorf("after the refusal the next wake is held %v (%s, %s), want held as refused, no_daemon", held, outcome, code)
	}
}

func TestRealProgramTierOneFileGivesTheLimitAndNothingElse(t *testing.T) {
	lab := testsessionpipe.Start(t)
	limits := lab.AddLimitsSink()
	dir := t.TempDir()
	a := New(config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, LimitsFile: limits}, dir)
	prompt := map[string]any{"prompt": testsessionpipe.Prompt, "permission_mode": "default"}
	observe := func(step string) decide.Observation {
		t.Helper()
		got, err := a.Observe(t.Context())
		if err != nil {
			t.Fatalf("%s: sessionpipe %s: %v", step, lab.Version, err)
		}
		if err := limitsRefusal(a); err != nil {
			t.Fatalf("%s: sessionpipe %s: the limits file was not read: %v", step, lab.Version, err)
		}
		return got
	}
	usage := func(fiveHour, sevenDay float64, reset time.Time) map[string]any {
		return map[string]any{"rate_limits": map[string]any{
			"five_hour": map[string]any{"used_percentage": fiveHour, "resets_at": reset.Unix()},
			"seven_day": map[string]any{"used_percentage": sevenDay, "resets_at": reset.Add(90 * time.Hour).Unix()}}}
	}
	reset := time.Now().Add(3 * time.Hour).Truncate(time.Second)

	lab.Step("SessionStart", map[string]any{"source": "startup", "model": "example-model"}, "session.started", 1)
	lab.Step("UserPromptSubmit", prompt, "turn.started", 1)
	lab.Hook("PreToolUse", map[string]any{"tool_name": "FictionalTool", "tool_input": map[string]any{"file_path": "/example/fictional-private-path.txt"}, "tool_use_id": "toolu_fictional1"})
	lab.WaitForLimits("tool.started", 1)
	lab.Step("Notification", map[string]any{"notification_type": "permission_prompt", "message": "Fictional permission request"}, "attention.needed", 1)
	lab.Step("Stop", map[string]any{"stop_hook_active": false, "last_assistant_message": "Fictional answer."}, "turn.ended", 1)
	if got := observe("a turn that ended well"); got.State != decide.Idle || got.ErrorClass != decide.ErrNone {
		t.Fatalf("sessionpipe %s: a turn that ended well read as state %q class %q, want idle", lab.Version, got.State, got.ErrorClass)
	}

	lab.Hook("StatusLine", usage(100, 41.5, reset))
	lab.WaitForLimits("limits.observed", 1)
	got := observe("an idle session with a spent window")
	if got.State != decide.Error || got.ErrorClass != decide.ErrRateLimit || !got.IdleUsageLimit || !got.ResetsAt.Equal(reset) || got.LimitWindow.Key != "five_hour" {
		t.Fatalf("sessionpipe %s: an idle session with a spent window read as state %q class %q idle limit %v reset %s window %q, want an idle usage limit on five_hour that resets %s",
			lab.Version, got.State, got.ErrorClass, got.IdleUsageLimit, got.ResetsAt, got.LimitWindow.Key, reset)
	}

	lab.Step("UserPromptSubmit", prompt, "turn.started", 2)
	lab.Step("StopFailure", map[string]any{"error": "rate_limit", "error_details": "Fictional error details"}, "turn.ended", 2)
	got = observe("an errored turn at a limit")
	if got.State != decide.Error || got.ErrorClass != decide.ErrRateLimit || got.IdleUsageLimit || !got.ResetsAt.Equal(reset) || got.LimitWindow.Key != "five_hour" {
		t.Fatalf("sessionpipe %s: an errored turn at a limit read as state %q class %q idle limit %v reset %s window %q, want error, rate_limit, reset %s, five_hour",
			lab.Version, got.State, got.ErrorClass, got.IdleUsageLimit, got.ResetsAt, got.LimitWindow.Key, reset)
	}

	lab.Step("UserPromptSubmit", prompt, "turn.started", 3)
	lab.Step("StopFailure", map[string]any{"error": "server_error", "error_details": "Fictional error details"}, "turn.ended", 3)
	if got := observe("an errored turn of an unlisted class"); got.State != decide.Error || got.ErrorClass != decide.ErrUnknown || !got.ResetsAt.IsZero() {
		t.Fatalf("sessionpipe %s: an unlisted class read as state %q class %q reset %s, want error, unknown and no reset", lab.Version, got.State, got.ErrorClass, got.ResetsAt)
	}

	written, err := os.ReadFile(limits)
	if err != nil {
		t.Fatal(err)
	}
	private := []string{testsessionpipe.Folder, "Fictional", "FictionalTool", "toolu_fictional1", "example-model", "example-machine", "server_error"}
	for _, word := range []string{"FictionalTool", "Fictional permission request", testsessionpipe.Folder} {
		if !strings.Contains(string(written), word) {
			t.Errorf("sessionpipe %s's tier-1 file does not hold %q, so this test does not show that it is dropped", lab.Version, word)
		}
	}
	for _, name := range []string{ReadStateFile, LimitsStateFile} {
		record, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range private {
			if strings.Contains(string(record), word) {
				t.Errorf("%s keeps %q from sessionpipe %s's files", name, word, lab.Version)
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("the reader keeps %d files, want its two records only", len(entries))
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

func TestRealProgramHoldsASecondWakeWhileTheFirstIsAnswered(t *testing.T) {
	standIn := testsessionpipe.BuildStandIn(t)
	lab := testsessionpipe.StartFor(t, testsessionpipe.StandInHarness, testsessionpipe.SessionID)
	if !lab.ServiceAllowed() {
		if os.Getenv(testsessionpipe.RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is not, so a wake sent while another is answered was not checked", testsessionpipe.RequiredEnv, testsessionpipe.ServiceEnv)
		}
		t.Skipf("set %s to run sessionpipe's control service in the scratch home and deliver a wake through it", testsessionpipe.ServiceEnv)
	}
	standIn.Join(lab)
	lab.Run("ask", "on", "--no-service")
	lab.StartService()
	target := config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Send: config.SessionpipeSendWakeOnly, CLI: lab.Program}
	dir := t.TempDir()
	release := standIn.Hold()

	a := New(target, dir)
	a.ackWindow = 2 * time.Second
	if err := a.Send(t.Context(), "Fictional first wake", adapter.ModeAuto); err != nil {
		t.Fatalf("the first wake through sessionpipe %s ended as %v, want it under way", lab.Version, err)
	}
	standIn.WaitForTurns(1)
	if _, pending := PendingWake(dir, time.Now()); !pending {
		t.Fatalf("while the stand-in agent is still answering, the first wake is not pending")
	}
	if rec, ok := a.loadAsk(); !ok || rec.Outcome != "delivering" {
		t.Fatalf("while the stand-in agent is still answering, the wake's record is %+v (read %v), want delivering", rec, ok)
	}

	b := New(target, dir)
	b.ackWindow = 2 * time.Second
	err := b.Send(t.Context(), "Fictional second wake", adapter.ModeAuto)
	var held adapter.ErrNotStarted
	if !errors.As(err, &held) || !strings.Contains(held.Reason, "previous wake") {
		t.Fatalf("a second wake while the first is answered ended as %v, want it not started because of the previous wake", err)
	}
	time.Sleep(time.Second)
	if got := standIn.Received(); len(got) != 1 || !strings.HasPrefix(got[0].Prompt, "Fictional first wake") {
		t.Fatalf("the stand-in agent received %+v, want only the first wake", got)
	}

	release()
	for until := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		rec, ok := a.loadAsk()
		if ok && rec.Outcome == "answered" {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("a minute after the stand-in agent answered, the wake's record is %+v (read %v), want answered", rec, ok)
		}
	}
	if _, pending := PendingWake(dir, time.Now()); pending {
		t.Errorf("after the answer the wake is still pending")
	}
	if got := standIn.Received(); len(got) != 1 {
		t.Errorf("the stand-in agent ran %d turns, want one", len(got))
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
	listening := func(context.Context) string { return "" }
	a := New(target, inPlace)
	a.ackWindow, a.listens = time.Minute, listening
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
	unheard := New(target, t.TempDir())
	if err := unheard.Send(t.Context(), wake, adapter.ModeAuto); !errors.As(err, new(adapter.ErrNotStarted)) || !strings.Contains(err.Error(), StartListening) {
		t.Fatalf("a wake through sessionpipe %s to an open session with no wait in it ended as %v, want none sent and what to type", lab.Version, err)
	}
	if again := standIn.Received(); len(again) != 1 {
		t.Fatalf("the stand-in agent ran %d turns, want the wake that was not sent to start none", len(again))
	}
	dir := t.TempDir()
	b := New(target, dir)
	b.ackWindow, b.listens = time.Minute, listening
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

func TestRealProgramWakesASessionThatIsListening(t *testing.T) {
	standIn := testsessionpipe.BuildClaudeCodeStandIn(t)
	lab := testsessionpipe.StartFor(t, testsessionpipe.Harness, testsessionpipe.SessionID)
	if !lab.ServiceAllowed() {
		if os.Getenv(testsessionpipe.RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is not, so a wake to a session with a sessionpipe wait in it was not checked", testsessionpipe.RequiredEnv, testsessionpipe.ServiceEnv)
		}
		t.Skipf("set %s to run sessionpipe's control service in the scratch home and wake a listening session through it", testsessionpipe.ServiceEnv)
	}
	standIn.Join(lab)
	lab.Run("ask", "on", "--no-service")
	stopService := lab.StartService()
	standIn.OpenInAWindow(lab)
	target := config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, Send: config.SessionpipeSendWakeOnly, CLI: lab.Program}
	if code := ListeningCode(t.Context(), target); code != CodeNotListening {
		t.Fatalf("with no wait in it, sessionpipe %s's status read as %q, want %q", lab.Version, code, CodeNotListening)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	heard := make(chan string, 1)
	defer func() {
		cancel()
		<-heard
	}()
	go func() {
		defer close(heard)
		out, err := lab.Output(ctx, lab.Program, []string{"wait", "--session", lab.Session})
		if err != nil {
			out = []byte("the wait failed: " + err.Error())
		}
		heard <- string(out)
	}()
	for until := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		code := ListeningCode(t.Context(), target)
		if code == "" {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("with a wait running, sessionpipe %s's status still reads as %q", lab.Version, code)
		}
	}
	const wake = "Fictional wake: continue the example task"
	a := New(target, t.TempDir())
	a.ackWindow = time.Second
	if err := a.Send(t.Context(), wake, adapter.ModeAuto); err != nil {
		t.Fatalf("a wake through sessionpipe %s to a listening session ended as %v, want it under way", lab.Version, err)
	}
	cleanupListeningWake(t, a, stopService)
	select {
	case got := <-heard:
		if !strings.Contains(got, wake) {
			t.Fatalf("the wait printed %q, want the wake text", got)
		}
	case <-ctx.Done():
		t.Fatal("the wait never printed the wake")
	}
	if got := standIn.Received(); len(got) != 0 {
		t.Errorf("the stand-in agent was started %d times, want the wake to go into the session and no copy", len(got))
	}
}

func cleanupListeningWake(t *testing.T, a *Adapter, stopService func()) {
	t.Helper()
	t.Cleanup(func() {
		mu := askLock(a.dir)
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			mu.Lock()
			rec, ok := a.loadAsk()
			mu.Unlock()
			if ok && rec.PID == 0 && rec.Outcome != "" && rec.Outcome != "delivering" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("after stopping the service the wake record is %+v (read %v), want a final outcome", rec, ok)
			}
		}
	})
	t.Cleanup(stopService)
}

func TestListeningWakeCleanupWaitsForFinalRecord(t *testing.T) {
	w := newWakeFixture(t, "slow-nodaemon")
	t.Run("wake", func(t *testing.T) {
		if err := w.a.Send(t.Context(), "Fictional wake", adapter.ModeAuto); err != nil {
			t.Fatal(err)
		}
		cleanupListeningWake(t, w.a, func() {
			if err := os.WriteFile(w.log+".release", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		})
		if rec, ok := w.a.loadAsk(); !ok || rec.Outcome != "delivering" {
			t.Fatalf("before cleanup got %+v, want a pending ask", rec)
		}
	})
	if rec, ok := w.a.loadAsk(); !ok || rec.Outcome != "refused" || rec.Code != CodeNoDaemon || rec.PID != 0 {
		t.Errorf("cleanup returned with %+v, want the final no-daemon refusal", rec)
	}
}
