package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

func TestStartGoalWritesProgressBesideTheGoalOnlyWhenAsked(t *testing.T) {
	if !progressBesideSupported {
		t.Skip("macOS and Linux only")
	}
	f := newGoalFixture(t, "example-goal-beside")
	beside := filepath.Join(f.project, "plan.progress.md")
	gitBefore, err := state.Fingerprint([]string{f.project})
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project, progressBeside: true}, "yes\n")
	if code != exitOK || !strings.Contains(out, beside+"\n  The same text, beside the goal file.") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	first, err := os.ReadFile(beside)
	if err != nil || !strings.HasPrefix(string(first), "Progress of example-goal-beside\n") || !strings.Contains(string(first), "Goal file: "+f.goal) {
		t.Fatalf("%v\n%s", err, first)
	}
	if b, _ := os.ReadFile(f.goal); string(b) != goalFixtureText {
		t.Fatalf("the goal file changed: %q", b)
	}
	before, _ := os.ReadDir(f.project)
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if rec := loadProgressRecord(cfg.Loop.StateDir); rec == nil || rec.Beside != beside {
		t.Fatalf("record: %+v", rec)
	}
	refreshProgressFile(cfg, supervise.Result{State: "active", Action: "wake"}, nil, progressTestNow)
	own, _ := os.ReadFile(progressFilePath(f.cfgPath))
	if got, _ := os.ReadFile(beside); !bytes.Equal(got, own) || !strings.Contains(string(got), "The agent is working. Looptender woke the agent.") {
		t.Fatalf("beside:\n%s\nown:\n%s", got, own)
	}
	if after, _ := os.ReadDir(f.project); len(after) != len(before) {
		t.Fatalf("the project holds %v, had %v", after, before)
	}
	if gitAfter, err := state.Fingerprint([]string{f.project}); err != nil || !state.SameProgress(gitBefore, gitAfter) {
		t.Fatalf("the untracked progress file counts as a change in Git: %v\n%s\n%s", err, gitBefore, gitAfter)
	}
	moved := f.project + "-moved"
	if err := os.Rename(f.project, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, f.project); err != nil {
		t.Fatal(err)
	}
	refreshProgressFile(cfg, supervise.Result{State: "idle", Action: "none"}, nil, progressTestNow.Add(time.Minute))
	if got, _ := os.ReadFile(filepath.Join(moved, "plan.progress.md")); !bytes.Equal(got, own) {
		t.Fatalf("a refresh followed a link to the folder:\n%s", got)
	}
	if err := os.Remove(f.project); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, f.project); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := f.start(t, startGoalOptions{project: f.project, progressBeside: true}, ""); code != exitUsage || !strings.Contains(errOut, "chosen only when a loop is first set up") {
		t.Fatalf("%d %s", code, errOut)
	}
	later := supervise.Result{State: "idle", Action: "none"}
	secret := filepath.Join(t.TempDir(), "private-notes.txt")
	for _, c := range []struct {
		name  string
		plant func() error
	}{
		{"a person's own file", func() error { return os.WriteFile(beside, []byte("My own fictional notes.\n"), 0o600) }},
		{"a link", func() error { return os.Symlink(secret, beside) }},
		{"a second name for another file", func() error { return os.Link(secret, beside) }},
	} {
		if err := os.WriteFile(secret, []byte("Progress of example-goal-beside\nfictional private text\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(beside); err != nil {
			t.Fatal(err)
		}
		if err := c.plant(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		was, _ := os.ReadFile(beside)
		refreshProgressFile(cfg, later, nil, progressTestNow.Add(time.Hour))
		if is, _ := os.ReadFile(beside); !bytes.Equal(was, is) {
			t.Errorf("%s was overwritten:\n%s", c.name, is)
		}
		if b, _ := os.ReadFile(secret); !strings.Contains(string(b), "fictional private text") {
			t.Errorf("%s: a file outside the project was overwritten", c.name)
		}
	}
	if err := os.Remove(beside); err != nil {
		t.Fatal(err)
	}
	refreshProgressFile(cfg, later, nil, progressTestNow.Add(2*time.Hour))
	if _, err := os.Lstat(beside); !os.IsNotExist(err) {
		t.Fatalf("a deleted progress file came back: %v", err)
	}
}

func TestStartGoalLeavesAnExistingFileBesideTheGoalAlone(t *testing.T) {
	if !progressBesideSupported {
		t.Skip("macOS and Linux only")
	}
	f := newGoalFixture(t, "example-goal-kept")
	beside := filepath.Join(f.project, "plan.progress.md")
	if err := os.WriteFile(beside, []byte("My own fictional notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project, progressBeside: true}, "yes\n")
	if code != exitOK || !strings.Contains(errOut, "no progress file is written beside the goal file") || !strings.Contains(out, progressFilePath(f.cfgPath)) {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if b, _ := os.ReadFile(beside); string(b) != "My own fictional notes.\n" {
		t.Fatalf("overwritten: %q", b)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if rec := loadProgressRecord(cfg.Loop.StateDir); rec == nil || rec.Beside != "" {
		t.Fatalf("record: %+v", rec)
	}
	refreshProgressFile(cfg, supervise.Result{State: "active", Action: "wake"}, nil, progressTestNow)
	if b, _ := os.ReadFile(beside); string(b) != "My own fictional notes.\n" {
		t.Fatalf("overwritten by a check: %q", b)
	}
}

func TestStartGoalWritesNothingBesideTheGoalByDefault(t *testing.T) {
	f := newGoalFixture(t, "example-goal-plain")
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitOK || strings.Contains(out, "beside the goal file") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if _, err := os.Lstat(filepath.Join(f.project, "plan.progress.md")); !os.IsNotExist(err) {
		t.Fatalf("a file was written beside the goal: %v", err)
	}
}
