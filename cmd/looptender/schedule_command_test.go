package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/schedule"
)

const envScheduleCommandHelper = "LOOPTENDER_TEST_SCHEDULE_COMMAND_CLI"

func scheduleCommandHelper() {
	if os.Getenv(envScheduleCommandHelper) == "" {
		return
	}
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func scheduleAsPerson(t *testing.T) {
	t.Helper()
	for _, n := range cortexAgentMarker {
		old, had := os.LookupEnv(n)
		os.Unsetenv(n)
		t.Cleanup(func() {
			if had {
				os.Setenv(n, old)
			} else {
				os.Unsetenv(n)
			}
		})
	}
}

func scheduleFakeProjects(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	old := schedule.Projects
	schedule.Projects = func(slug string) (schedule.Project, error) {
		if slug != "example-project" {
			return schedule.Project{}, errors.New("project is not registered; run looptender cortex init first")
		}
		return schedule.Project{Slug: slug, MemoryDir: filepath.Join(dir, "memory")}, nil
	}
	t.Cleanup(func() { schedule.Projects = old })
}

func (c *scheduleCLI) addSweep(want int, extra ...string) schedule.Schedule {
	c.t.Helper()
	out := c.run(want, append([]string{"add", "--name", "Example sweep", "--command", schedule.CommandCortexAuditTurns, "--slug", "example-project", "--cron", "30 6 * * *", "--timezone", "UTC", "--json"}, extra...)...)
	if want != exitOK {
		return schedule.Schedule{}
	}
	var added struct {
		Schedule schedule.Schedule `json:"schedule"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		c.t.Fatalf("%v\n%s", err, out)
	}
	return added.Schedule
}

func scheduleSessionMarkers() []string {
	return slices.DeleteFunc(slices.Clone(cortexAgentMarker), func(name string) bool { return name == menuOriginVar })
}

func TestScheduleIsRefusedWholeUnderTheMenuMarker(t *testing.T) {
	c := newScheduleCLI(t)
	scheduleFakeProjects(t)
	scheduleAsPerson(t)
	s := c.addSweep(exitOK)
	for _, value := range []string{menuOriginAgent, ""} {
		t.Setenv(menuOriginVar, value)
		for _, args := range [][]string{
			{"add", "--name", "Example sweep", "--command", schedule.CommandCortexAuditTurns, "--slug", "example-project", "--every", "24h"},
			{"enable", s.ID, "--revision", s.Revision}, {"run-now", s.ID, "--revision", s.Revision}, {"tick"}, {"list"}, {"disable", s.ID},
		} {
			if out := c.run(exitFailed, args...); !strings.Contains(out, menuOriginRefusal) {
				t.Fatalf("schedule %v under the menu marker (%q): %q", args, value, out)
			}
		}
	}
	os.Unsetenv(menuOriginVar)
	if out := c.run(exitOK, "list"); !strings.Contains(out, s.ID) || strings.Count(out, s.ID) != 1 {
		t.Fatalf("a refused command changed the schedules: %q", out)
	}
}

func TestScheduleCommandJobIsAPersonStep(t *testing.T) {
	for _, marker := range scheduleSessionMarkers() {
		t.Run(marker, func(t *testing.T) {
			c := newScheduleCLI(t)
			scheduleFakeProjects(t)
			scheduleAsPerson(t)
			t.Setenv(marker, "example-marker")
			if out := c.run(exitFailed, "add", "--name", "Example sweep", "--command", schedule.CommandCortexAuditTurns, "--slug", "example-project", "--every", "24h"); !strings.Contains(out, "BB threads and supervised sessions are refused") {
				t.Fatalf("refusal %q", out)
			}
			if out := c.run(exitOK, "list"); !strings.Contains(out, "No owned schedules") {
				t.Fatalf("a refused add saved something: %q", out)
			}
			os.Unsetenv(marker)
			s := c.addSweep(exitOK)
			os.Setenv(marker, "example-marker")
			c.run(exitFailed, "enable", s.ID, "--revision", s.Revision)
			c.run(exitFailed, "run-now", s.ID, "--revision", s.Revision)
			os.Unsetenv(marker)
			c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
			c.runner.result = schedule.Result{Started: true, Stopped: true}
			c.run(exitOK, "run-now", s.ID, "--revision", s.Revision, "--key", "example-1")
			c.run(exitOK, "tick")
			os.Setenv(marker, "example-marker")
			c.run(exitFailed, "reconcile", s.ID, "--occurrence", s.ID+"@manual-example-1", "--outcome", "failed")
			c.run(exitOK, "disable", s.ID)
			os.Unsetenv(marker)
			c.run(exitOK, "reconcile", s.ID, "--occurrence", s.ID+"@manual-example-1", "--outcome", "failed")
		})
	}
}

func TestScheduleAgentJobsKeepTheirCallers(t *testing.T) {
	c := newScheduleCLI(t)
	scheduleAsPerson(t)
	t.Setenv(control.SupervisedLoopVar, "example-loop")
	c.run(exitOK, "add", "--name", "Example", "--route", "example-large", "--prompt-file", c.prompt, "--workdir", filepath.Dir(c.prompt), "--every", "1h")
}

func TestScheduleCommandAddRefusals(t *testing.T) {
	c := newScheduleCLI(t)
	scheduleFakeProjects(t)
	scheduleAsPerson(t)
	sweep := []string{"add", "--name", "Example sweep", "--command", schedule.CommandCortexAuditTurns, "--every", "24h"}
	c.run(exitUsage, sweep...)
	c.run(exitUsage, append(sweep, "--slug", "example-project", "--max-cost-usd", "5.01")...)
	c.run(exitUsage, append(sweep, "--slug", "example-project", "--max-cost-usd", "0")...)
	c.run(exitUsage, append(sweep, "--slug", "example-project", "--route", "example-large")...)
	c.run(exitUsage, append(sweep, "--slug", "example-project", "--workdir", filepath.Dir(c.prompt))...)
	c.run(exitUsage, "add", "--name", "Example", "--route", "example-large", "--prompt-file", c.prompt, "--workdir", filepath.Dir(c.prompt), "--every", "1h", "--slug", "example-project")
	c.run(exitUsage, "add", "--name", "Example", "--route", "example-large", "--prompt-file", c.prompt, "--workdir", filepath.Dir(c.prompt), "--every", "1h", "--max-cost-usd", "0.5")
	c.run(exitFailed, "add", "--name", "Example sweep", "--command", "shell", "--slug", "example-project", "--every", "24h")
	c.run(exitFailed, "add", "--name", "Example sweep", "--command", schedule.CommandCortexAuditTurns, "--slug", "example-project", "--every", "6h")
	c.run(exitFailed, append(sweep, "--slug", "example-other")...)
	c.run(exitFailed, append(sweep, "--slug", "example-project", "--timeout", "45m")...)
	if out := c.run(exitOK, "list"); !strings.Contains(out, "No owned schedules") {
		t.Fatalf("a refused add saved something: %q", out)
	}
	s := c.addSweep(exitOK, "--max-cost-usd", "5")
	c.addSweep(exitFailed)
	out := c.run(exitOK, "show", s.ID)
	for _, want := range []string{"Command: looptender cortex audit turns --since 24h --slug example-project --max-cost-usd 5 --json", "Runs no agent session", "Memory directory: ", "Current revision: " + s.Revision, "Disabled"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
}

type scheduleKindRunner struct{ commands, agents int }

func (r *scheduleKindRunner) Run(_ context.Context, job schedule.Job, started func(int) error) schedule.Result {
	if job.Command != nil {
		r.commands++
	} else {
		r.agents++
	}
	if err := started(4242); err != nil {
		return schedule.Result{Started: true, Stopped: true}
	}
	z := 0
	return schedule.Result{Started: true, ExitCode: &z, Completed: true}
}

func TestScheduleTickInAMarkedSessionLeavesCommandJobs(t *testing.T) {
	for _, marker := range append([]string{""}, scheduleSessionMarkers()...) {
		name := marker
		if name == "" {
			name = "person"
		}
		t.Run(name, func(t *testing.T) {
			c := newScheduleCLI(t)
			scheduleFakeProjects(t)
			scheduleAsPerson(t)
			kinds := &scheduleKindRunner{}
			scheduleExecutor = func(string) schedule.Executor { return kinds }
			s := c.addSweep(exitOK)
			c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
			c.run(exitOK, "run-now", s.ID, "--revision", s.Revision, "--key", "example-1")
			c.run(exitOK, "add", "--name", "Example", "--route", "example-large", "--prompt-file", c.prompt, "--workdir", filepath.Dir(c.prompt), "--every", "1h")
			var agent scheduleListOut
			if err := json.Unmarshal([]byte(c.run(exitOK, "list", "--json")), &agent); err != nil {
				t.Fatal(err)
			}
			a := agent.Items[1]
			c.run(exitOK, "run-now", a.ID, "--revision", a.Revision, "--key", "example-1")
			if marker != "" {
				t.Setenv(marker, "example-marker")
			}
			out := c.run(exitOK, "tick")
			if marker == "" {
				if kinds.commands != 1 || kinds.agents != 1 {
					t.Fatalf("control: commands %d agents %d\n%s", kinds.commands, kinds.agents, out)
				}
				return
			}
			if kinds.commands != 0 || kinds.agents != 1 || !strings.Contains(out, s.ID+": a command schedule; this executor runs in a BB thread or supervised session") {
				t.Fatalf("commands %d agents %d\n%s", kinds.commands, kinds.agents, out)
			}
			var hist []schedule.Occurrence
			if err := json.Unmarshal([]byte(c.run(exitOK, "history", s.ID, "--json")), &hist); err != nil || len(hist) != 1 || hist[0].State != schedule.StateRequested {
				t.Fatalf("history %v %+v", err, hist)
			}
		})
	}
}

func TestScheduleDaemonInAMarkedSessionLeavesCommandJobs(t *testing.T) {
	for _, marked := range []bool{true, false} {
		c := newScheduleCLI(t)
		scheduleFakeProjects(t)
		scheduleAsPerson(t)
		kinds := &scheduleKindRunner{}
		scheduleExecutor = func(string) schedule.Executor { return kinds }
		oldEvery := scheduleDaemonEvery
		scheduleDaemonEvery = 10 * time.Millisecond
		s := c.addSweep(exitOK)
		c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
		c.run(exitOK, "run-now", s.ID, "--revision", s.Revision, "--key", "example-1")
		if marked {
			t.Setenv(control.SupervisedLoopVar, "example-loop")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var out, errb bytes.Buffer
		code := scheduleCommand(env{ctx: ctx, stdout: &out, stderr: &errb}, []string{"daemon"})
		cancel()
		scheduleDaemonEvery = oldEvery
		os.Unsetenv(control.SupervisedLoopVar)
		switch {
		case code != exitOK:
			t.Fatalf("daemon exit %d: %s", code, errb.String())
		case marked && (kinds.commands != 0 || !strings.Contains(out.String(), s.ID+": a command schedule; this executor runs in a BB thread or supervised session")):
			t.Fatalf("a marked daemon ran a command job: %d\n%s", kinds.commands, out.String())
		case !marked && kinds.commands != 1:
			t.Fatalf("control: a person's daemon ran %d command jobs\n%s", kinds.commands, out.String())
		}
	}
}
