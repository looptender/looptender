//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
)

func TestGoalCLIPrivateMetadataAndRevisions(t *testing.T) {
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "spec.json")
	write(t, input, `{"title":"PRIVATE-TITLE","objectiveRefs":["PRIVATE-OBJECTIVE"],"acceptanceRefs":["PRIVATE-ACCEPTANCE"],"authorizationRefs":["PRIVATE-AUTHORITY"],"nextAction":{"summary":"PRIVATE-NEXT"},"evidenceRefs":["PRIVATE-EVIDENCE"]}`, 0600)
	for _, cmd := range []string{"enable", "pause", "stop", "complete", "await-user"} {
		if code, _, err := f.run(cmd); code != 0 {
			t.Fatal(err)
		}
	}
	before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
	code, out, errs := f.run("goal", "create", "--file", input, "--json")
	var first control.GoalSummary
	if code != 0 || json.Unmarshal([]byte(out), &first) != nil || first.Revision != 1 {
		t.Fatalf("%s %s", out, errs)
	}
	for _, args := range [][]string{
		{"goal", "show"}, {"goal", "show", "--json"}, {"status"}, {"status", "--json"},
		{"goal", "revise", "--id", first.ID, "--revision", "1", "--file", input, "--json"},
	} {
		code, out, errs := f.run(args...)
		if code != 0 || strings.Contains(out+errs, "PRIVATE-") {
			t.Fatalf("%v: %s %s", args, out, errs)
		}
	}
	code, out, errs = f.run("goal", "show", "--private")
	var full control.Goal
	if code != 0 || json.Unmarshal([]byte(out), &full) != nil || full.ID != first.ID || len(full.Revisions) != 2 || !strings.Contains(out, "PRIVATE-TITLE") {
		t.Fatal("private view unavailable", errs)
	}
	if code, _, _ := f.run("goal", "revise", "--id", first.ID, "--revision", "1", "--file", input); code == 0 {
		t.Fatal("stale revision accepted")
	}
	if code, _, _ := f.run("goal", "create", "--file", input); code == 0 {
		t.Fatal("goal replaced")
	}
	after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
	if string(before) != string(after) {
		t.Fatal("goal edit changed holds")
	}
	if f.read("calls") != "" || f.read("probes") != "" {
		t.Fatal("metadata commands touched provider")
	}
	history, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, "runs.jsonl"))
	if strings.Contains(string(history), "PRIVATE-") {
		t.Fatal("private goal leaked to run history")
	}
	// Completion and resume retain metadata; they do not imply goal acceptance.
	if code, _, errs := f.run("resume"); code != 0 {
		t.Fatal(errs)
	}
	code, out, errs = f.run("goal", "show", "--json")
	var current control.GoalSummary
	if code != 0 || json.Unmarshal([]byte(out), &current) != nil || current.ID != first.ID || current.Revision != 2 || current.State != "recorded" {
		t.Fatal(out, errs)
	}
}

func TestGoalCLILocksOwnershipAndCorruption(t *testing.T) {
	f := newFixture(t)
	t.Setenv("BB_THREAD_ID", "thr_fixture_owner")
	cfg, _ := config.Load(f.cfg)
	input := filepath.Join(t.TempDir(), "spec.json")
	write(t, input, `{"title":"PRIVATE-TITLE","objectiveRefs":["private"],"acceptanceRefs":["private"]}`, 0600)
	if code, _, errs := f.run("enable"); code != 0 {
		t.Fatal(errs)
	}
	held, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	oldWait := goalLockWait
	goalLockWait = 0
	code, _, _ := f.run("goal", "create", "--file", input)
	goalLockWait = oldWait
	held.Release()
	if code != exitSkipped {
		t.Fatalf("tick lock: %d", code)
	}
	t.Setenv("BB_THREAD_ID", "thr_fixture_other")
	if code, _, _ := f.run("goal", "create", "--file", input); code == 0 {
		t.Fatal("conflicting owner accepted")
	}
	if _, err := os.Stat(filepath.Join(cfg.Loop.StateDir, control.GoalName)); !os.IsNotExist(err) {
		t.Fatal("failed create wrote goal")
	}
	t.Setenv("BB_THREAD_ID", "thr_fixture_owner")
	write(t, filepath.Join(cfg.Loop.StateDir, control.GoalName), "PRIVATE-CORRUPTION", 0600)
	for _, args := range [][]string{{"goal", "show"}, {"goal", "create", "--file", input}, {"status", "--json"}, {"status"}} {
		code, out, errs := f.run(args...)
		if strings.Contains(out+errs, "PRIVATE-") {
			t.Fatal("private error leaked")
		}
		if args[0] == "goal" && code == 0 {
			t.Fatal("corrupt goal accepted")
		}
		if args[0] == "status" && (code != 0 || !strings.Contains(out, "goal record unavailable")) {
			t.Fatal("missing status error", out, errs)
		}
	}
	// Metadata corruption does not stop the ordinary control path.
	if code, _, errs := f.run("stop"); code != 0 {
		t.Fatal(errs)
	}
}

func TestGoalCLIInvalidInputIsRedacted(t *testing.T) {
	f := newFixture(t)
	input := filepath.Join(t.TempDir(), "spec.json")
	write(t, input, `{"PRIVATE-UNKNOWN":"secret"}`, 0600)
	for _, args := range [][]string{
		{"goal", "create", "--file", input},
		{"goal", "create", "--file", input, "--private"},
		{"goal", "revise", "--file", input},
		{"goal", "show", "--file", input},
		{"goal", "create", "--file", filepath.Dir(input)},
	} {
		code, out, errs := f.run(args...)
		if code != exitUsage || strings.Contains(out+errs, "PRIVATE-") || strings.Contains(out+errs, "secret") {
			t.Fatalf("%d %s %s", code, out, errs)
		}
	}
	if f.read("calls") != "" || f.read("probes") != "" {
		t.Fatal("invalid goal called provider")
	}
}

func TestGoalCLIConfigErrorsAreRedacted(t *testing.T) {
	f := newFixture(t)
	input := filepath.Join(t.TempDir(), "spec.json")
	write(t, input, `{"title":"PRIVATE-TITLE","objectiveRefs":["private"],"acceptanceRefs":["private"]}`, 0600)
	// YAML decoder errors can contain private configuration values.
	write(t, f.cfg, "version: 1\nloop:\n  progress:\n    stall_after: PRIVATE-CONFIG-VALUE\n", 0600)
	for _, args := range [][]string{
		{"goal", "create", "--file", input},
		{"goal", "revise", "--file", input, "--id", "goal_0123456789abcdef0123456789abcdef", "--revision", "1"},
		{"goal", "show"},
		{"goal", "show", "--private"},
	} {
		code, out, errs := f.run(args...)
		if code != exitUsage || strings.Contains(out+errs, "PRIVATE-") || !strings.Contains(errs, "configuration unavailable or invalid") {
			t.Fatalf("%v: %d %s %s", args, code, out, errs)
		}
	}
	if f.read("calls") != "" || f.read("probes") != "" {
		t.Fatal("invalid config called provider")
	}
}

// A goal edit waits a short while for the loop's check lock, as the daemon
// holds it only for a check, and, when it is still held, says who holds it
// and that running the command again in a few seconds is the fix.
func TestGoalEditWaitsForTheCheckLockAndSaysToRetry(t *testing.T) {
	f := newFixture(t)
	t.Setenv("BB_THREAD_ID", "thr_fixture_owner")
	cfg, _ := config.Load(f.cfg)
	input := filepath.Join(t.TempDir(), "spec.json")
	write(t, input, `{"title":"example","objectiveRefs":["example"],"acceptanceRefs":["example"]}`, 0600)
	if code, _, errs := f.run("enable"); code != 0 {
		t.Fatal(errs)
	}
	old := goalLockWait
	goalLockWait = 300 * time.Millisecond
	t.Cleanup(func() { goalLockWait = old; lockRetried = nil })

	// Held for the whole wait: nothing saved, exit 75, and the message names
	// the daemon or another command and says to retry in a few seconds.
	held, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	code, _, errs := f.run("goal", "create", "--file", input)
	held.Release()
	if code != exitSkipped || time.Since(start) < goalLockWait {
		t.Fatalf("held check lock: code=%d after %s: %s", code, time.Since(start), errs)
	}
	for _, want := range []string{"goal create:", "held by the daemon", "another looptender command", "held only briefly", "No goal was saved", "again in a few seconds"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("message missing %q: %q", want, errs)
		}
	}
	if _, err := os.Stat(filepath.Join(cfg.Loop.StateDir, control.GoalName)); !os.IsNotExist(err) {
		t.Fatal("goal written while the lock was held")
	}

	// Released during the wait: the edit goes through.
	held, err = lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	lockRetried = func() { held.Release() }
	if code, _, errs := f.run("goal", "create", "--file", input); code != exitOK {
		t.Fatalf("create after the lock was released: %d %s", code, errs)
	}
	lockRetried = nil

	// The control lock, held by another command, gets the same message.
	code, out, _ := f.run("goal", "show", "--json")
	var g control.GoalSummary
	if code != exitOK || json.Unmarshal([]byte(out), &g) != nil {
		t.Fatalf("goal show: %d %s", code, out)
	}
	ctl, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Control)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errs = f.run("goal", "revise", "--id", g.ID, "--revision", "1", "--file", input)
	ctl.Release()
	if code != exitSkipped || !strings.Contains(errs, "goal revise:") || !strings.Contains(errs, "again in a few seconds") {
		t.Fatalf("held control lock: code=%d %q", code, errs)
	}
}
