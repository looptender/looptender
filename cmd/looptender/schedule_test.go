package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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

	routes, account string
}

const scheduleCLIRoute = "  - {id: example-large, provider: claude-code, model: example-large, group: example-a, enter: headless}\n"

func (c *scheduleCLI) writeRoutes(rows ...string) {
	c.t.Helper()
	text := "version: 1\nroutes:\n" + strings.ReplaceAll(strings.Join(rows, ""), "ACCOUNT", c.account)
	if err := os.WriteFile(c.routes, []byte(text), 0o600); err != nil {
		c.t.Fatal(err)
	}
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
	c.routes = filepath.Join(dir, "routes.yaml")
	c.account = filepath.Join(dir, "account")
	if err := os.MkdirAll(c.account, 0o700); err != nil {
		t.Fatal(err)
	}
	c.writeRoutes(scheduleCLIRoute)
	t.Setenv("LOOPTENDER_ROUTES_FILE", c.routes)
	t.Setenv("KEEPGOING_ROUTES_FILE", "")
	oldNow, oldExec := scheduleNow, scheduleExecutor
	scheduleNow = func() time.Time { return c.now }
	scheduleExecutor = func(string) schedule.Executor { return c.runner }
	t.Cleanup(func() { scheduleNow, scheduleExecutor = oldNow, oldExec })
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

const (
	scheduleCLIMetered = "  - {id: example-metered, provider: claude-code, model: example-large, group: example-b, enter: headless, billing: metered, account_dir: ACCOUNT}\n"
	scheduleCLIOff     = "  - {id: example-off, provider: claude-code, model: example-large, group: example-c, enter: headless, disabled: true}\n"
	scheduleCLIAccount = "  - {id: example-account, provider: claude-code, model: example-large, group: example-d, enter: headless, account_dir: ACCOUNT}\n"
)

func (c *scheduleCLI) addArgs(route string) []string {
	return []string{"add", "--name", "Example", "--route", route, "--prompt-file", c.prompt, "--workdir", filepath.Dir(c.prompt), "--every", "1h"}
}

func (c *scheduleCLI) writeAccountSettings(text string) {
	c.t.Helper()
	path := filepath.Join(c.account, "settings.json")
	if err := os.MkdirAll(c.account, 0o700); err != nil {
		c.t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil && !os.IsNotExist(err) {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func TestScheduleAddRefusesTheRoutesStudioRefuses(t *testing.T) {
	list := func(rows ...string) func(*scheduleCLI) { return func(c *scheduleCLI) { c.writeRoutes(rows...) } }
	for name, tc := range map[string]struct {
		setup         func(c *scheduleCLI)
		route, reason string
	}{
		"metered":      {list(scheduleCLIRoute, scheduleCLIMetered), "example-metered", "This route is metered."},
		"switched off": {list(scheduleCLIRoute, scheduleCLIOff), "example-off", "This route is switched off"},
		"not listed":   {list(scheduleCLIRoute), "example-none", "This route is not in the standard route list"},
		"billing mismatch": {func(c *scheduleCLI) {
			c.writeRoutes(scheduleCLIAccount)
			c.writeAccountSettings(`{"apiKeyHelper":"example-helper"}`)
		}, "example-account", "declared billing does not match"},
		"unreadable list": {list("  - [\n"), "example-large", "The standard route list cannot be read."},
		"no list": {func(c *scheduleCLI) {
			if err := os.Remove(c.routes); err != nil {
				c.t.Fatal(err)
			}
		}, "example-large", "This route is not in the standard route list"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newScheduleCLI(t)
			tc.setup(c)
			if _, reply := scheduleAddRouteNamed(tc.route); reply == nil || !strings.Contains(reply.Result.Text, tc.reason) {
				t.Fatalf("Studio's answer %+v", reply)
			}
			for _, args := range [][]string{c.addArgs(tc.route), append(c.addArgs(tc.route), "--json")} {
				out := c.run(exitFailed, args...)
				if strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "schedule add: ") || !strings.Contains(out, tc.reason) ||
					!strings.Contains(out, "looptender routes list") || !strings.HasSuffix(out, "No schedule was added.\n") {
					t.Fatalf("refusal %q", out)
				}
			}
			if _, err := os.Stat(os.Getenv(schedule.DirEnv)); !os.IsNotExist(err) {
				t.Fatalf("a refused add wrote the schedules folder: %v", err)
			}
		})
	}
}

func TestScheduleAddRefusesUnreadableAccountSettings(t *testing.T) {
	for name, unreadable := range map[string]func(*scheduleCLI){
		"broken": breakScheduleSettings, "not allowed": denyScheduleSettings, "no folder": removeScheduleAccount,
	} {
		t.Run(name, func(t *testing.T) {
			c := newScheduleCLI(t)
			c.writeRoutes(scheduleCLIAccount)
			unreadable(c)
			if _, reply := scheduleAddRouteNamed("example-account"); reply == nil || reply.Result.Code != scheduleAddRouteUnavailable || !strings.HasPrefix(reply.Result.Text, scheduleSettingsUnreadable) {
				t.Fatalf("Studio's answer %+v", reply)
			}
			if out := c.run(exitFailed, c.addArgs("example-account")...); out != `schedule add: route "example-account" cannot be used. `+scheduleSettingsUnreadable+" No schedule was added.\n" {
				t.Fatalf("refusal %q", out)
			}
			for field, reason := range map[string]string{"billing: metered": schedule.ReasonRouteMetered, "disabled: true": schedule.ReasonRouteOff} {
				c.writeRoutes(strings.Replace(scheduleCLIAccount, "}", ", "+field+"}", 1))
				if _, refused := scheduleUsableRoute("example-account"); refused == nil || refused.Reason != reason {
					t.Fatalf("%s: %+v", field, refused)
				}
			}
			c.writeRoutes(scheduleCLIAccount)
			c.writeAccountSettings("{}")
			c.run(exitOK, c.addArgs("example-account")...)
		})
	}
}

func (c *scheduleCLI) addExample(route string) schedule.Schedule {
	c.t.Helper()
	var added struct {
		Schedule schedule.Schedule `json:"schedule"`
	}
	if err := json.Unmarshal([]byte(c.run(exitOK, append(c.addArgs(route), "--json")...)), &added); err != nil {
		c.t.Fatal(err)
	}
	return added.Schedule
}

func (c *scheduleCLI) only() scheduleView {
	c.t.Helper()
	var list scheduleListOut
	if err := json.Unmarshal([]byte(c.run(exitOK, "list", "--json")), &list); err != nil || len(list.Items) != 1 {
		c.t.Fatalf("list %+v %v", list, err)
	}
	return list.Items[0]
}

func (c *scheduleCLI) runs(id string) []schedule.Occurrence {
	c.t.Helper()
	var hist []schedule.Occurrence
	if err := json.Unmarshal([]byte(c.run(exitOK, "history", id, "--json")), &hist); err != nil {
		c.t.Fatal(err)
	}
	return hist
}

const scheduleSettingsUnreadable = "This route's account settings cannot be read, so Looptender cannot tell whether the route is paid. Correct settings.json in the route's account folder, or its permissions."

func breakScheduleSettings(c *scheduleCLI) { c.writeAccountSettings("{") }

func denyScheduleSettings(c *scheduleCLI) {
	c.t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		c.t.Skip("file permissions do not stop this user from reading")
	}
	c.writeAccountSettings("{}")
	if err := os.Chmod(filepath.Join(c.account, "settings.json"), 0); err != nil {
		c.t.Fatal(err)
	}
}

func removeScheduleAccount(c *scheduleCLI) {
	c.t.Helper()
	if err := os.RemoveAll(c.account); err != nil {
		c.t.Fatal(err)
	}
}

var scheduleRouteRefusals = map[string]struct {
	refuse       func(c *scheduleCLI)
	reason, text string
	unresolved   bool
}{
	"metered": {func(c *scheduleCLI) {
		c.writeRoutes(strings.Replace(scheduleCLIAccount, "}", ", billing: metered}", 1))
	}, schedule.ReasonRouteMetered, "This route is metered.", false},
	"switched off": {func(c *scheduleCLI) {
		c.writeRoutes(strings.Replace(scheduleCLIAccount, "}", ", disabled: true}", 1))
	}, schedule.ReasonRouteOff, "This route is switched off", false},
	"billing mismatch": {func(c *scheduleCLI) {
		c.writeAccountSettings(`{"apiKeyHelper":"example-helper"}`)
	}, schedule.ReasonRouteBillingMismatch, "declared billing does not match", false},
	"broken settings":      {breakScheduleSettings, schedule.ReasonRouteBillingUnreadable, scheduleSettingsUnreadable, false},
	"settings not allowed": {denyScheduleSettings, schedule.ReasonRouteBillingUnreadable, scheduleSettingsUnreadable, false},
	"no account folder":    {removeScheduleAccount, schedule.ReasonRouteBillingUnreadable, scheduleSettingsUnreadable, false},
	"not listed":           {func(c *scheduleCLI) { c.writeRoutes(scheduleCLIRoute) }, schedule.ReasonRouteNotListed, "not in the standard route list", true},
	"unreadable list":      {func(c *scheduleCLI) { c.writeRoutes("  - [\n") }, schedule.ReasonRouteListUnreadable, "cannot be read", true},
}

func TestARefusedRouteCannotBeEnabledOrRunFromATerminal(t *testing.T) {
	for name, tc := range scheduleRouteRefusals {
		t.Run(name, func(t *testing.T) {
			c := newScheduleCLI(t)
			c.writeRoutes(scheduleCLIAccount)
			s := c.addExample("example-account")
			tc.refuse(c)
			for sub, unchanged := range map[string]string{"enable": "Nothing was changed.", "run-now": "No run was requested."} {
				out := c.run(exitFailed, sub, s.ID, "--revision", s.Revision)
				if strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "schedule "+sub+`: route "example-account" cannot be used. `) ||
					!strings.Contains(out, tc.text) || !strings.HasSuffix(out, unchanged+"\n") {
					t.Fatalf("%s: %q", sub, out)
				}
			}
			if v := c.only(); v.Enabled || v.Last != nil || !strings.Contains(v.DefinitionError, tc.text) || (v.CurrentRevision == "") != tc.unresolved {
				t.Fatalf("view %+v", v)
			}
			c.run(exitOK, "tick")
			if c.runner.jobs != 0 {
				t.Fatal("a session started")
			}
		})
	}
}

func TestTheExecutorRefusesARouteThatChangedAfterEnabling(t *testing.T) {
	for name, tc := range scheduleRouteRefusals {
		t.Run(name, func(t *testing.T) {
			c := newScheduleCLI(t)
			c.writeRoutes(scheduleCLIAccount)
			s := c.addExample("example-account")
			c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
			c.run(exitOK, "run-now", s.ID, "--revision", s.Revision, "--key", "example-1")
			tc.refuse(c)
			c.now = c.now.Add(time.Hour)
			c.run(exitOK, "tick")
			hist := c.runs(s.ID)
			if c.runner.jobs != 0 || len(hist) != 2 {
				t.Fatalf("%d sessions, history %+v", c.runner.jobs, hist)
			}
			for _, o := range hist {
				if o.State != schedule.StateSkipped || o.Reason != tc.reason || o.Attempt != "" || !o.Started.IsZero() || o.PID != 0 {
					t.Fatalf("occurrence %+v", o)
				}
			}
			if out := c.run(exitOK, "history", s.ID); strings.Count(out, "skipped ("+tc.reason+")") != 2 {
				t.Fatalf("history %q", out)
			}
			v := c.only()
			if !v.Enabled || v.EnabledRevision != s.Revision || v.Route != "example-account" || v.Hold != nil || v.NextFire != nil || v.NextFireBasis != tc.reason ||
				!strings.Contains(v.Action, tc.text) || !strings.Contains(v.Action, "schedule disable "+s.ID) ||
				strings.Contains(v.Action, "looptender routes on example-account") != (tc.reason == schedule.ReasonRouteOff) {
				t.Fatalf("view %+v", v)
			}
			if out := c.run(exitOK, "show", s.ID); !strings.Contains(out, tc.text) || strings.Contains(out, "Current revision: unavailable") != tc.unresolved {
				t.Fatalf("show %q", out)
			}

			c.writeRoutes(scheduleCLIAccount)
			c.writeAccountSettings("{}")
			c.run(exitOK, "tick")
			if c.runner.jobs != 0 {
				t.Fatal("a refused occurrence ran later")
			}
			c.now = c.now.Add(time.Hour)
			c.run(exitOK, "tick")
			if hist := c.runs(s.ID); c.runner.jobs != 1 || len(hist) != 3 || hist[0].State != schedule.StateSucceeded {
				t.Fatalf("after the route came back: %d sessions, %+v", c.runner.jobs, hist)
			}
		})
	}
}

func TestCommandSchedulesNeedNoRoute(t *testing.T) {
	c := newScheduleCLI(t)
	scheduleFakeProjects(t)
	scheduleAsPerson(t)
	c.writeRoutes("  - [\n")
	s := c.addSweep(exitOK)
	c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
	c.run(exitOK, "run-now", s.ID, "--revision", s.Revision)
	c.run(exitOK, "tick")
	if hist := c.runs(s.ID); c.runner.jobs != 1 || len(hist) != 1 || hist[0].State != schedule.StateSucceeded {
		t.Fatalf("%d runs, %+v", c.runner.jobs, hist)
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
	start := " Start one in a terminal there and keep it running: looptender schedule daemon.\n"
	silent := enabled + "Will not fire until a schedule executor runs; slots from before it was enabled are not run.\n"

	if out := c.run(exitOK, "enable", id, "--revision", rev); out != silent+"No schedule executor has ever run on the computer running Looptender, so no schedule runs, even when enabled."+start {
		t.Fatalf("never ran: %q", out)
	}
	c.run(exitOK, "tick")
	if out := c.run(exitOK, "enable", id, "--revision", rev); out != enabled+"Fires from now on; earlier slots are not run.\n" {
		t.Fatalf("recent: %q", out)
	}
	c.now = c.now.Add(time.Hour)
	if out := c.run(exitOK, "enable", id, "--revision", rev); out != silent+"No schedule executor is running on the computer running Looptender, so no schedule runs, even when enabled."+start {
		t.Fatalf("stopped: %q", out)
	}
}

func TestAMissingSettingsFileDoesNotRefuseASchedule(t *testing.T) {
	c := newScheduleCLI(t)
	c.writeRoutes(scheduleCLIAccount)
	if _, err := os.Stat(filepath.Join(c.account, "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("settings.json: %v", err)
	}
	s := c.addExample("example-account")
	c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
	c.run(exitOK, "run-now", s.ID, "--revision", s.Revision, "--key", "example-1")
	c.run(exitOK, "tick")
	c.now = c.now.Add(time.Hour)
	c.run(exitOK, "tick")
	if hist := c.runs(s.ID); c.runner.jobs != 2 || len(hist) != 2 || hist[0].State != schedule.StateSucceeded || hist[1].State != schedule.StateSucceeded {
		t.Fatalf("%d sessions, history %+v", c.runner.jobs, hist)
	}
}
