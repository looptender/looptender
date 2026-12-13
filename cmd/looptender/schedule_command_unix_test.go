//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/schedule"
)

func scheduleSweepFixture(t *testing.T) (checkTurnFixture, string) {
	t.Helper()
	f := newCheckTurnFixture(t)
	scheduleAsPerson(t)
	now := time.Now().UTC().Truncate(time.Second)
	f.touch(t, now.Add(-72*time.Hour))
	login := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", login)
	var turns [][2]string
	for i := 0; i < 8; i++ {
		turns = append(turns, [2]string{"why did you skip the example review again", "Sorry, from now on I'll run the example review first."})
	}
	writeAuditTranscript(t, filepath.Join(login, "projects"), f.repo, now.Add(-10*time.Hour), turns)
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := "#!/bin/sh\ncat >/dev/null\necho call >> '" + calls + "'\necho '{\"is_error\":false,\"result\":\"[]\",\"total_cost_usd\":0.45}'\n"
	write(t, filepath.Join(bin, "claude"), script, 0o700)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(envScheduleCommandHelper, "1")
	t.Setenv(schedule.DirEnv, filepath.Join(t.TempDir(), "schedules"))
	return f, calls
}

func runSweepOnce(t *testing.T, cost string) (schedule.Occurrence, int, checkTurnFixture) {
	t.Helper()
	f, calls := scheduleSweepFixture(t)
	c := &scheduleCLI{t: t, now: time.Now().UTC()}
	oldNow, oldExec := scheduleNow, scheduleExecutor
	scheduleNow = func() time.Time { return c.now }
	scheduleExecutor = func(dir string) schedule.Executor { return schedule.ProcessExecutor{Dir: filepath.Join(dir, "run")} }
	t.Cleanup(func() { scheduleNow, scheduleExecutor = oldNow, oldExec })
	out := c.run(exitOK, "add", "--name", "Example sweep", "--command", schedule.CommandCortexAuditTurns, "--slug", "example-svc", "--every", "24h", "--max-cost-usd", cost, "--json")
	var added struct {
		Schedule schedule.Schedule `json:"schedule"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s := added.Schedule
	c.run(exitOK, "run-now", s.ID, "--revision", s.Revision, "--key", "example-1")
	c.run(exitOK, "tick")
	var hist []schedule.Occurrence
	if err := json.Unmarshal([]byte(c.run(exitOK, "history", s.ID, "--json")), &hist); err != nil || len(hist) != 1 {
		t.Fatalf("history %v %+v", err, hist)
	}
	raw, _ := os.ReadFile(calls)
	return hist[0], strings.Count(string(raw), "call"), f
}

func TestScheduledSweepStopsAtItsCostCapAndWritesProposalsOnly(t *testing.T) {
	o, calls, f := runSweepOnce(t, "0.50")
	if o.State != schedule.StateSucceeded || o.Reason != schedule.ReasonStoppedAtCostCap || o.ExitCode == nil || *o.ExitCode != 0 {
		t.Fatalf("occurrence %+v", o)
	}
	if calls != 1 {
		t.Fatalf("the stand-in model was called %d times under a $0.50 cap at $0.45 a call", calls)
	}
	log, err := os.ReadFile(filepath.Join(f.memoryDir, ".proposals", "turn-audit", "runs.jsonl"))
	if err != nil || !strings.Contains(string(log), `"stoppedAtCap":true`) || !strings.Contains(string(log), `"maxCostUsd":0.5`) {
		t.Fatalf("run log %v %s", err, log)
	}
	var outside []string
	_ = filepath.WalkDir(f.memoryDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(p, string(filepath.Separator)+".proposals"+string(filepath.Separator)) {
			outside = append(outside, filepath.Base(p))
		}
		return nil
	})
	if strings.Join(outside, ",") != "example-note.md" {
		t.Fatalf("the sweep wrote outside its proposals: %v", outside)
	}
}

func TestScheduledSweepUnderAHigherCapIsComplete(t *testing.T) {
	o, calls, _ := runSweepOnce(t, "5")
	if o.State != schedule.StateSucceeded || o.Reason != "" || calls < 2 {
		t.Fatalf("occurrence %+v calls %d", o, calls)
	}
}

func TestScheduleProjectFollowsTheMemorySymlink(t *testing.T) {
	f := newCheckTurnFixture(t)
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	if err := os.Rename(f.memoryDir, first); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(second, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(first, f.memoryDir); err != nil {
		t.Fatal(err)
	}
	p, err := scheduleCortexProject("example-svc")
	want, _ := filepath.EvalSymlinks(first)
	if err != nil || p.MemoryDir != want || p.Slug != "example-svc" {
		t.Fatalf("project %+v %v, want %s", p, err, want)
	}
	s := schedule.Schedule{Name: "Example sweep", JobKind: schedule.JobCommand, Command: schedule.CommandCortexAuditTurns, Slug: "example-svc", MaxCostUSD: 0.5, Missed: schedule.MissedCoalesce, Timeout: "30m0s", Trigger: schedule.Trigger{Kind: schedule.KindEvery, Every: "24h", Anchor: time.Date(2026, 12, 8, 6, 30, 0, 0, time.UTC)}}
	before, err := s.CurrentRevision(scheduleRoutes)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.memoryDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, f.memoryDir); err != nil {
		t.Fatal(err)
	}
	after, err := s.CurrentRevision(scheduleRoutes)
	if err != nil || after == before {
		t.Fatalf("revision %s then %s (%v): a re-pointed memory directory kept its revision", before, after, err)
	}
	if err := os.Remove(f.memoryDir); err != nil {
		t.Fatal(err)
	}
	if _, err := scheduleCortexProject("example-svc"); err == nil {
		t.Fatal("a missing memory directory resolved")
	}
}
