//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/testexec"
)

const standInClaudeReceiving = `#!/bin/sh
input=$(cat)
if [ -n "$input" ]; then printf '%s\n' "$input" > "$EXAMPLE_RECEIVED"; fi
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000002","result":"OK"}'
`

func TestStartGoalShowsTheMessageTheAgentReceives(t *testing.T) {
	f := newGoalFixture(t, "example-goal-received")
	standIn, _ := f.lookPath("claude")
	if err := os.MkdirAll(filepath.Dir(standIn), 0o700); err != nil {
		t.Fatal(err)
	}
	testexec.Script(t, standIn, standInClaudeReceiving)
	received := filepath.Join(f.root, "received.txt")
	t.Setenv("EXAMPLE_RECEIVED", received)
	t.Setenv("PATH", filepath.Dir(standIn)+":/usr/bin:/bin")
	code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "show\nyes\n")
	if code != exitOK {
		t.Fatalf("%d %s %s", code, out, errOut)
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
	if want := startGoalWithID(shown, goal.ID); strings.TrimRight(string(got), "\n") != strings.TrimRight(want, "\n") {
		t.Errorf("the agent received a message the review did not show.\nshown:\n%s\n\nreceived:\n%s", want, got)
	}
	if !strings.Contains(shown, startGoalIDPlaceholder) || strings.Contains(string(got), startGoalIDPlaceholder) {
		t.Errorf("the goal id placeholder is not where it should be")
	}
	if progress := readText(t, progressFilePath(f.cfgPath)); !strings.Contains(progress, "Looptender woke the agent.") || strings.Contains(progress, "NOT STARTED") {
		t.Errorf("the check did not write the progress file\n%s", progress)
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
