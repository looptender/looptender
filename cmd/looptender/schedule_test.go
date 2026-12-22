package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/schedule"
)

type scheduleFakeRunner struct {
	jobs   int
	result schedule.Result
}

func (r *scheduleFakeRunner) Run(_ context.Context, _ schedule.Job, started func(int) error) schedule.Result {
	r.jobs++
	if err := started(4242); err != nil {
		return schedule.Result{Started: true, Stopped: true}
	}
	return r.result
}

type scheduleCLI struct {
	t      *testing.T
	now    time.Time
	runner *scheduleFakeRunner
	prompt string
}

func newScheduleCLI(t *testing.T) *scheduleCLI {
	dir := t.TempDir()
	t.Setenv(schedule.DirEnv, filepath.Join(dir, "schedules"))
	c := &scheduleCLI{t: t, now: time.Date(2026, 12, 7, 9, 30, 0, 0, time.UTC), prompt: filepath.Join(dir, "prompt.md")}
	z := 0
	c.runner = &scheduleFakeRunner{result: schedule.Result{Started: true, ExitCode: &z, Completed: true}}
	if err := os.WriteFile(c.prompt, []byte("Tidy the fictional example notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldNow, oldRoutes, oldExec := scheduleNow, scheduleRoutes, scheduleExecutor
	scheduleNow = func() time.Time { return c.now }
	scheduleRoutes = func(id string) (schedule.Route, error) {
		if id != "example-large" {
			return schedule.Route{}, errors.New("no such route")
		}
		return schedule.Route{ID: id, Provider: "claude-code", Model: "example-large"}, nil
	}
	scheduleExecutor = func(string) schedule.Executor { return c.runner }
	t.Cleanup(func() { scheduleNow, scheduleRoutes, scheduleExecutor = oldNow, oldRoutes, oldExec })
	return c
}

func (c *scheduleCLI) run(want int, args ...string) string {
	c.t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"schedule"}, args...), &out, &errb)
	if code != want {
		c.t.Fatalf("schedule %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, want, out.String(), errb.String())
	}
	return out.String() + errb.String()
}

func TestScheduleCommandJourney(t *testing.T) {
	c := newScheduleCLI(t)
	out := c.run(exitOK, "add", "--name", "Example notes", "--route", "example-large", "--prompt-file", c.prompt,
		"--workdir", filepath.Dir(c.prompt), "--cron", "0 9 * * *", "--timezone", "Europe/Berlin", "--json")
	var added struct {
		Schedule  schedule.Schedule `json:"schedule"`
		NextFires []time.Time       `json:"next_fires"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	id, rev := added.Schedule.ID, added.Schedule.Revision
	if added.Schedule.Enabled() || len(added.NextFires) != 3 || !added.NextFires[0].Equal(time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("added %+v", added)
	}
	if !regexp.MustCompile(`^sch_[0-9a-f]{12}$`).MatchString(id) {
		t.Fatalf("id %q", id)
	}

	c.now = time.Date(2026, 12, 8, 8, 0, 30, 0, time.UTC)
	c.run(exitOK, "tick")
	if c.runner.jobs != 0 {
		t.Fatal("a disabled schedule ran")
	}

	c.run(exitUsage, "enable", id)
	c.run(exitFailed, "enable", id, "--revision", "r0000000000000000")
	c.run(exitOK, "enable", id, "--revision", rev)
	c.now = time.Date(2026, 12, 9, 8, 0, 30, 0, time.UTC)
	if out := c.run(exitOK, "tick"); !strings.Contains(out, id+"@20261209T0800Z: succeeded") {
		t.Fatalf("tick output %q", out)
	}
	c.run(exitOK, "tick")
	if c.runner.jobs != 1 {
		t.Fatalf("ran %d times", c.runner.jobs)
	}

	z := 0
	c.runner.result = schedule.Result{Started: true, ExitCode: &z, Declined: true, Class: "refused"}
	c.now = time.Date(2026, 12, 10, 8, 0, 30, 0, time.UTC)
	c.run(exitOK, "tick")
	var list scheduleListOut
	if err := json.Unmarshal([]byte(c.run(exitOK, "list", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	v := list.Items[0]
	if v.Hold == nil || v.NextFireBasis != "held" || !strings.Contains(v.Action, "schedule reconcile "+id) || list.Executor != "recent" {
		t.Fatalf("list %+v", v)
	}
	c.run(exitFailed, "run-now", id, "--revision", rev)
	c.run(exitOK, "reconcile", id, "--occurrence", v.Hold.ID, "--outcome", "failed")

	c.runner.result = schedule.Result{Started: true, ExitCode: &z, Completed: true}
	c.run(exitOK, "run-now", id, "--revision", rev, "--key", "example-1")
	c.now = c.now.Add(20 * time.Minute)
	c.run(exitOK, "tick")
	if c.runner.jobs != 3 {
		t.Fatalf("ran %d times", c.runner.jobs)
	}
	var hist []schedule.Occurrence
	if err := json.Unmarshal([]byte(c.run(exitOK, "history", id, "--json")), &hist); err != nil {
		t.Fatal(err)
	}
	if len(hist) != 3 || hist[0].ID != id+"@manual-example-1" || hist[0].State != schedule.StateSucceeded || hist[1].State != schedule.StateReconciled {
		t.Fatalf("history %+v", hist)
	}

	c.run(exitOK, "disable", id)
	c.now = time.Date(2026, 12, 11, 8, 0, 30, 0, time.UTC)
	c.run(exitOK, "tick")
	if c.runner.jobs != 3 {
		t.Fatal("a disabled schedule ran")
	}
	if out := c.run(exitOK, "show", id); !strings.Contains(out, "Disabled") || !strings.Contains(out, "0 9 * * * in Europe/Berlin") ||
		!strings.Contains(out, "Runs: claude-code, model example-large") || !strings.Contains(out, "Prompt: 34 bytes, SHA-256 ") || !strings.Contains(out, "Current revision: "+rev) {
		t.Fatalf("show %q", out)
	}
}

func TestScheduleAddRefusals(t *testing.T) {
	c := newScheduleCLI(t)
	base := []string{"add", "--name", "Example", "--route", "example-large", "--prompt-file", c.prompt, "--workdir", filepath.Dir(c.prompt)}
	c.run(exitUsage, base...)
	c.run(exitUsage, append(base, "--cron", "0 9 * * *", "--every", "1h")...)
	c.run(exitFailed, append(base, "--cron", "*/5 * * * *", "--timezone", "UTC")...)
	c.run(exitFailed, append(base, "--cron", "0 9 * * *")...)
	c.run(exitFailed, append(base, "--every", "5m")...)
	c.run(exitFailed, "add", "--name", "Example", "--route", "missing-route", "--prompt-file", c.prompt, "--workdir", filepath.Dir(c.prompt), "--every", "1h")
	c.run(exitFailed, "add", "--name", "Example", "--route", "example-large", "--prompt-file", "relative.md", "--workdir", filepath.Dir(c.prompt), "--every", "1h")
	if out := c.run(exitOK, "list"); !strings.Contains(out, "No owned schedules") {
		t.Fatalf("a refused add saved something: %q", out)
	}
}

func TestScheduleEnableSaysWhetherAnExecutorRuns(t *testing.T) {
	c := newScheduleCLI(t)
	var added struct {
		Schedule schedule.Schedule `json:"schedule"`
	}
	out := c.run(exitOK, "add", "--name", "Example notes", "--route", "example-large", "--prompt-file", c.prompt,
		"--workdir", filepath.Dir(c.prompt), "--every", "6h", "--json")
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatal(err)
	}
	id, rev := added.Schedule.ID, added.Schedule.Revision
	enabled := "Enabled " + id + " at revision " + rev + ". "
	start := " Start one in your own terminal and keep it running: looptender schedule daemon.\n"
	silent := enabled + "Will not fire until a schedule executor runs; slots from before it was enabled are not run.\n"

	if out := c.run(exitOK, "enable", id, "--revision", rev); out != silent+"No schedule executor has ever run on this device, so no schedule runs, even when enabled."+start {
		t.Fatalf("never ran: %q", out)
	}
	c.run(exitOK, "tick")
	if out := c.run(exitOK, "enable", id, "--revision", rev); out != enabled+"Fires from now on; earlier slots are not run.\n" {
		t.Fatalf("recent: %q", out)
	}
	c.now = c.now.Add(time.Hour)
	if out := c.run(exitOK, "enable", id, "--revision", rev); out != silent+"No schedule executor is running on this device, so no schedule runs, even when enabled."+start {
		t.Fatalf("stopped: %q", out)
	}
}
