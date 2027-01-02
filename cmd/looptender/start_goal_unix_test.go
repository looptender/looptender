//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/testexec"
)

const standInClaudeReceiving = `#!/bin/sh
input=$(cat)
if [ -n "$input" ]; then printf '%s\n' "$input" > "$EXAMPLE_RECEIVED"; fi
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000002","result":"OK"}'
`

func shownAndReceived(t *testing.T, f goalFixture) (string, string) {
	t.Helper()
	standIn, _ := f.lookPath("claude")
	if err := os.MkdirAll(filepath.Dir(standIn), 0o700); err != nil {
		t.Fatal(err)
	}
	testexec.Script(t, standIn, standInClaudeReceiving)
	received := filepath.Join(f.root, "received.txt")
	t.Setenv("EXAMPLE_RECEIVED", received)
	t.Setenv("PATH", filepath.Dir(standIn)+string(os.PathListSeparator)+os.Getenv("PATH"))
	code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "show\nyes\n")
	if code != exitOK || *f.starts != 1 {
		t.Fatalf("%d %d %s %s", code, *f.starts, out, errOut)
	}
	_, rest, found := strings.Cut(out, "----- first message -----\n")
	shown, _, ended := strings.Cut(rest, "\n----- end -----")
	if !found || !ended {
		t.Fatalf("no first message was shown\n%s", out)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cli := cfg.Loop.Claude.CLI; cli != "" && cli != standIn {
		t.Fatalf("the loop would run %s, not the stand-in", cli)
	}
	if _, err := control.Update(cfg.Loop.StateDir, func(c *control.File) { c.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	var checkOut, checkErr bytes.Buffer
	tickOnce(env{context.Background(), &checkOut, &checkErr}, cfg, time.Now(), false, false)
	got, err := os.ReadFile(received)
	if err != nil {
		t.Fatalf("the stand-in agent received nothing: %v\n%s\n%s", err, checkOut.String(), checkErr.String())
	}
	goal, err := control.LoadGoal(cfg.Loop.StateDir)
	if err != nil || goal == nil {
		t.Fatalf("goal: %v", err)
	}
	want := startGoalWithID(shown, goal.ID)
	if strings.TrimRight(string(got), "\n") != strings.TrimRight(want, "\n") {
		t.Errorf("the agent received a message the review did not show.\nshown:\n%s\n\nreceived:\n%s", want, got)
	}
	if !strings.Contains(shown, startGoalIDPlaceholder) || strings.Contains(string(got), startGoalIDPlaceholder) {
		t.Errorf("the goal id placeholder is not where it should be")
	}
	if progress := readText(t, progressFilePath(f.cfgPath)); !strings.Contains(progress, "Looptender woke the agent.") || strings.Contains(progress, "NOT STARTED") {
		t.Errorf("the check did not write the progress file\n%s", progress)
	}
	return shown, string(got)
}

func registerExampleProject(t *testing.T, f goalFixture) string {
	t.Helper()
	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", f.project, "--slug", "example-app", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	var rep cortexInitReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Canonical.Path == "" {
		t.Fatalf("cortex init report: %v %s", err, out)
	}
	return rep.Canonical.Path
}

func TestStartGoalShowsTheMessageTheAgentReceives(t *testing.T) {
	t.Run("a plain project", func(t *testing.T) {
		shown, _ := shownAndReceived(t, newGoalFixture(t, "example-goal-received"))
		if strings.Contains(shown, "memoryDir") {
			t.Errorf("a memory folder in a project that has none\n%s", shown)
		}
	})
	t.Run("a project registered with Cortex", func(t *testing.T) {
		setupCortexInitTestEnv(t)
		f := newGoalFixture(t, "example-goal-cortex")
		memory := registerExampleProject(t, f)
		shown, got := shownAndReceived(t, f)
		if !strings.Contains(shown, memory) || !strings.Contains(got, memory) {
			t.Errorf("the memory folder %s is not in the first message\n%s", memory, shown)
		}
	})
	t.Run("a project with a working agreement", func(t *testing.T) {
		setupCortexInitTestEnv(t)
		f := newGoalFixture(t, "example-goal-agreement")
		digests := filepath.Join(f.root, "agreement-digests")
		prevDir, prevPerson, prevNow, prevInput := agreementDigestDir, agreementByPerson, agreementNow, agreementInput
		t.Cleanup(func() {
			agreementDigestDir, agreementByPerson, agreementNow, agreementInput = prevDir, prevPerson, prevNow, prevInput
		})
		agreementDigestDir = func() (string, error) { return digests, nil }
		agreementByPerson = func() bool { return true }
		agreementNow = func() time.Time { return time.Date(2030, 1, 5, 9, 30, 0, 0, time.UTC) }
		agreementInput = func() io.Reader { return strings.NewReader("") }
		memory := registerExampleProject(t, f)
		if code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "local"); code != exitOK {
			t.Fatalf("agreement set failed (%d): %s", code, errOut)
		}
		plain := prompt.WorkingAgreement{}.WakeText("")
		shown, got := shownAndReceived(t, f)
		cfg, err := config.Load(f.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		agreed := prompt.WorkingAgreementObserver(cfg.Loop.StateDir).WakeText("")
		if agreed == plain || strings.TrimSpace(agreed) == "" {
			t.Fatalf("the fixture's agreement adds nothing to a wake: %q", agreed)
		}
		if !strings.Contains(shown, strings.TrimSpace(agreed)) || !strings.Contains(got, strings.TrimSpace(agreed)) || !strings.Contains(shown, memory) {
			t.Errorf("the working agreement is not in the first message\n%s", shown)
		}
	})
}

type answersAfter struct {
	lines  []string
	before func()
}

func (a *answersAfter) Read(p []byte) (int, error) {
	if a.before != nil {
		a.before()
		a.before = nil
	}
	if len(a.lines) == 0 {
		return 0, io.EOF
	}
	n := copy(p, a.lines[0]+"\n")
	a.lines = a.lines[1:]
	return n, nil
}

func TestStartGoalAgainAfterTheSavedMessageDiffered(t *testing.T) {
	setupCortexInitTestEnv(t)
	f := newGoalFixture(t, "example-goal-differed")
	memory := registerExampleProject(t, f)
	o := startGoalOptions{goal: f.goal, name: f.name, agent: "codex", project: f.project}
	var out, errOut bytes.Buffer
	answers := &answersAfter{lines: []string{"yes"}, before: func() {
		if err := os.RemoveAll(memory); err != nil {
			t.Error(err)
		}
	}}
	code := startFromGoal(env{context.Background(), &out, &errOut}, o, answers, f.lookPath)
	if code != exitFailed || *f.starts != 0 || !strings.Contains(errOut.String(), "not word for word the one the review showed") {
		t.Fatalf("a changed first message started the agent: %d %d\n%s\n%s", code, *f.starts, out.String(), errOut.String())
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if rec := loadProgressRecord(cfg.Loop.StateDir); rec == nil || !rec.MessageDiffered || rec.GoalFile != f.goal {
		t.Fatalf("the record does not say the message differed: %+v", rec)
	}
	code, again, againErr := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
	if code != exitOK || *f.starts != 1 {
		t.Fatalf("%d %d %s %s", code, *f.starts, again, againErr)
	}
	for _, want := range []string{"was not word for word the one that review showed", "read all of it", "First message, exactly as the agent receives it", initGoalFileTask} {
		if !strings.Contains(again, want) {
			t.Errorf("the second review lacks %q\n%s", want, again)
		}
	}
	if strings.Contains(again, "This review shows what is saved now.") || strings.Contains(again, memory) {
		t.Errorf("the second review is the soft one, or shows a memory folder that was not saved\n%s", again)
	}
	if rec := loadProgressRecord(cfg.Loop.StateDir); rec == nil || rec.MessageDiffered {
		t.Fatalf("the record still says the message differed after a confirmed review: %+v", rec)
	}
}

func TestStartGoalDiscardsAYesTypedBeforeTheReview(t *testing.T) {
	realInput, realOutput := initInputIsTerminal, startGoalOutputIsTerminal
	f := newGoalFixture(t, "example-goal-typed-ahead")
	initInputIsTerminal, startGoalOutputIsTerminal = realInput, realOutput
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { master.Close(); slave.Close() })
	out, errOut := &lockedBuffer{}, &lockedBuffer{}
	go func() { _, _ = io.Copy(out, master) }()
	if _, err := master.Write([]byte("yes\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	done := make(chan int, 1)
	go func() {
		done <- startFromGoal(env{context.Background(), slave, errOut}, startGoalOptions{goal: f.goal, name: f.name, agent: "codex", project: f.project}, slave, f.lookPath)
	}()
	question := "Type yes to start the agent"
	deadline := time.Now().Add(60 * time.Second)
	for !strings.Contains(out.String(), question) {
		select {
		case code := <-done:
			t.Fatalf("ended (%d) before the question:\n%s\n%s", code, out.String(), errOut.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no question:\n%s\n%s", out.String(), errOut.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case code := <-done:
		t.Fatalf("a yes typed before the review was taken as the answer (%d):\n%s", code, out.String())
	case <-time.After(time.Second):
	}
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Fatalf("something was written before an answer: %v", err)
	}
	if _, err := master.Write([]byte("yes\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != exitOK || *f.starts != 1 {
			t.Fatalf("%d %d\n%s\n%s", code, *f.starts, out.String(), errOut.String())
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("the answer typed after the review was not read:\n%s", out.String())
	}
}

func TestStartGoalRefusesAGoalClaudeCodeCannotRead(t *testing.T) {
	outsideGoal := func(t *testing.T, f goalFixture, folder string) string {
		t.Helper()
		dir := filepath.Join(f.root, folder)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		goal := filepath.Join(dir, "plan.txt")
		if err := os.WriteFile(goal, []byte(goalFixtureText), 0o600); err != nil {
			t.Fatal(err)
		}
		return goal
	}
	t.Run("a plain path outside the project gets a rule for that one file", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-outside")
		goal := outsideGoal(t, f, "desk")
		code, out, errOut := f.start(t, startGoalOptions{goal: goal, agent: "claude", project: f.project}, "yes\n")
		if code != exitOK || !strings.Contains(out, "Read "+goal) || !strings.Contains(out, "the goal file is outside the project") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		cfg, err := config.Load(f.cfgPath)
		if err != nil || strings.Count(strings.Join(cfg.Loop.Claude.ExtraArgs, " "), "Read(") != 1 {
			t.Fatalf("read rules: %v %v", err, cfg.Loop.Claude.ExtraArgs)
		}
	})
	for _, c := range []struct {
		name, folder string
		o            startGoalOptions
		err          string
	}{
		{"a space in the path", "my desk", startGoalOptions{agent: "claude"}, "contains a space"},
		{"read only", "desk", startGoalOptions{agent: "claude", readOnly: true}, "which was turned off"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGoalFixture(t, "example-goal-unreadable")
			c.o.goal, c.o.project = outsideGoal(t, f, c.folder), f.project
			code, out, errOut := f.start(t, c.o, "yes\n")
			if code == exitOK || !strings.Contains(errOut, c.err) || !strings.Contains(errOut, "Move the goal file into the project folder "+f.project) || strings.Contains(out, "Review: start loop") {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			f.wroteNothing(t)
		})
	}
	t.Run("codex reads outside the project", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-codex-outside")
		goal := outsideGoal(t, f, "my desk")
		if code, out, errOut := f.start(t, startGoalOptions{goal: goal, agent: "codex", project: f.project}, "yes\n"); code != exitOK {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
	})
}

func TestCheckSaysEachTimeThatTheProgressRecordWasNotSaved(t *testing.T) {
	f := newGoalFixture(t, "example-goal-unsaved")
	shownAndReceived(t, f)
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if rec == nil {
		t.Fatal("no progress record")
	}
	rec.Checks = nil
	if err := saveProgressRecord(cfg.Loop.StateDir, *rec); err != nil {
		t.Fatal(err)
	}
	old := progressRecordSave
	t.Cleanup(func() { progressRecordSave = old })
	progressRecordSave = func(string, progressRecord) error { return errors.New("fictional save failure") }
	for check := 1; check <= 2; check++ {
		var out, errOut bytes.Buffer
		tickOnce(env{context.Background(), &out, &errOut}, cfg, time.Now(), false, false)
		if got := strings.Count(errOut.String(), "looptender's record of this loop's progress files could not be saved (fictional save failure)"); got != 1 {
			t.Fatalf("check %d said it %d times:\n%s", check, got, errOut.String())
		}
		if !strings.Contains(errOut.String(), "Each check says this until the record can be saved") {
			t.Fatalf("check %d:\n%s", check, errOut.String())
		}
	}
}
