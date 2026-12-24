package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/schedule"
)

const (
	scheduleDefaultMismatchHome       = "This route names no account folder, so it uses the default Claude Code login. The route's declared billing does not match settings.json in ~/.claude. Remove the API key, key helper or custom endpoint there, or use a route with its own subscription account folder."
	scheduleDefaultUnreadableHome     = "This route names no account folder, so it uses the default Claude Code login. Looptender cannot read settings.json in ~/.claude, so it cannot tell whether the route is paid. Correct the file or its permissions."
	scheduleDefaultMismatchVariable   = "The route's declared billing does not match settings.json in the folder CLAUDE_CONFIG_DIR names."
	scheduleDefaultUnreadableVariable = "Looptender cannot read settings.json in the folder CLAUDE_CONFIG_DIR names"
	scheduleDefaultUntold             = "Looptender cannot tell which folder that is"

	schedulePlantedValue  = "example-planted-value-0000"
	schedulePaidHelper    = `{"apiKeyHelper":"/private/example/` + schedulePlantedValue + `"}`
	schedulePaidKey       = `{"env":{"ANTHROPIC_API_KEY":"` + schedulePlantedValue + `"}}`
	scheduleLocalEndpoint = `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:47199/` + schedulePlantedValue + `"}}`
)

func scheduleHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, ".claude")
}

func scheduleWriteSettings(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAScheduleOnTheDefaultLoginIsRefusedWhenItIsPaidOrUnreadable(t *testing.T) {
	for name, tc := range map[string]struct {
		refuse       func(t *testing.T, home string)
		reason, text string
	}{
		"key helper": {func(t *testing.T, home string) { scheduleWriteSettings(t, home, schedulePaidHelper) }, schedule.ReasonRouteBillingMismatch, scheduleDefaultMismatchHome},
		"key":        {func(t *testing.T, home string) { scheduleWriteSettings(t, home, schedulePaidKey) }, schedule.ReasonRouteBillingMismatch, scheduleDefaultMismatchHome},
		"endpoint":   {func(t *testing.T, home string) { scheduleWriteSettings(t, home, scheduleLocalEndpoint) }, schedule.ReasonRouteBillingMismatch, scheduleDefaultMismatchHome},
		"broken":     {func(t *testing.T, home string) { scheduleWriteSettings(t, home, "{") }, schedule.ReasonRouteBillingUnreadable, scheduleDefaultUnreadableHome},
		"not a folder": {func(t *testing.T, home string) {
			if err := os.WriteFile(home, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, schedule.ReasonRouteBillingUnreadable, scheduleDefaultUnreadableHome},
		"inherited folder": {func(t *testing.T, _ string) {
			dir := t.TempDir()
			scheduleWriteSettings(t, dir, schedulePaidHelper)
			t.Setenv("CLAUDE_CONFIG_DIR", dir)
		}, schedule.ReasonRouteBillingMismatch, scheduleDefaultMismatchVariable},
		"inherited folder unreadable": {func(t *testing.T, _ string) {
			dir := t.TempDir()
			scheduleWriteSettings(t, dir, "[]")
			t.Setenv("CLAUDE_CONFIG_DIR", dir)
		}, schedule.ReasonRouteBillingUnreadable, scheduleDefaultUnreadableVariable},
		"relative folder": {func(t *testing.T, _ string) { t.Setenv("CLAUDE_CONFIG_DIR", "example-relative") }, schedule.ReasonRouteBillingUnreadable, scheduleDefaultUntold},
		"empty folder":    {func(t *testing.T, _ string) { t.Setenv("CLAUDE_CONFIG_DIR", "") }, schedule.ReasonRouteBillingUnreadable, scheduleDefaultUntold},
	} {
		t.Run(name, func(t *testing.T) {
			home := scheduleHome(t)
			c := newScheduleCLI(t)
			s := c.addExample("example-large")
			c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
			c.run(exitOK, "run-now", s.ID, "--revision", s.Revision, "--key", "example-1")
			tc.refuse(t, home)

			if _, reply := scheduleAddRouteNamed("example-large"); reply == nil || reply.Result.Code != scheduleAddRouteUnavailable || !strings.Contains(reply.Result.Text, tc.text) {
				t.Fatalf("Studio's answer %+v", reply)
			}
			for _, args := range [][]string{c.addArgs("example-large"), {"enable", s.ID, "--revision", s.Revision}, {"run-now", s.ID, "--revision", s.Revision, "--key", "example-2"}} {
				out := c.run(exitFailed, args...)
				if strings.Count(out, "\n") != 1 || !strings.Contains(out, `route "example-large" cannot be used. `) || !strings.Contains(out, tc.text) || strings.Contains(out, schedulePlantedValue) {
					t.Fatalf("%s: %q", args[0], out)
				}
			}
			c.now = c.now.Add(time.Hour)
			c.run(exitOK, "tick")
			hist := c.runs(s.ID)
			if c.runner.jobs != 0 || len(hist) != 2 {
				t.Fatalf("%d sessions, history %+v", c.runner.jobs, hist)
			}
			for _, o := range hist {
				if o.State != schedule.StateSkipped || o.Reason != tc.reason || !o.Started.IsZero() {
					t.Fatalf("occurrence %+v", o)
				}
			}
			if v := c.only(); !v.Enabled || v.NextFireBasis != tc.reason || !strings.Contains(v.Action, tc.text) || strings.Contains(v.Action, schedulePlantedValue) {
				t.Fatalf("view %+v", v)
			}
		})
	}
}

func TestAScheduleOnTheDefaultLoginRunsWhenNothingShowsItIsPaid(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, home string){
		"no folder": func(*testing.T, string) {},
		"no settings": func(t *testing.T, home string) {
			scheduleWriteSettings(t, home, "{}")
			_ = os.Remove(filepath.Join(home, "settings.json"))
		},
		"plain setting": func(t *testing.T, home string) { scheduleWriteSettings(t, home, `{"model":"example-model"}`) },
		"only the folder in use is read": func(t *testing.T, home string) {
			scheduleWriteSettings(t, home, schedulePaidHelper)
			dir := t.TempDir()
			scheduleWriteSettings(t, dir, "{}")
			t.Setenv("CLAUDE_CONFIG_DIR", dir)
		},
	} {
		t.Run(name, func(t *testing.T) {
			home := scheduleHome(t)
			setup(t, home)
			c := newScheduleCLI(t)
			s := c.addExample("example-large")
			c.run(exitOK, "enable", s.ID, "--revision", s.Revision)
			c.now = c.now.Add(time.Hour)
			c.run(exitOK, "tick")
			if c.runner.jobs != 1 {
				t.Fatalf("%d sessions, %+v", c.runner.jobs, c.runs(s.ID))
			}
		})
	}
}

func TestAPaidDefaultLoginRefusesOnlyTheSchedulesThatUseIt(t *testing.T) {
	scheduleWriteSettings(t, scheduleHome(t), schedulePaidHelper)
	c := newScheduleCLI(t)
	bb := strings.NewReplacer("example-large, provider", "example-thread, provider", "enter: headless", "enter: same_conversation").Replace(scheduleCLIRoute)
	codex := strings.NewReplacer("example-large, provider: claude-code", "example-codex, provider: codex").Replace(scheduleCLIRoute)
	c.writeRoutes(scheduleCLIRoute, scheduleCLIAccount, scheduleCLIOff, bb, codex)
	for id, reason := range map[string]string{
		"example-large": schedule.ReasonRouteBillingMismatch, "example-thread": schedule.ReasonRouteBillingMismatch,
		"example-off": schedule.ReasonRouteOff, "example-account": "", "example-codex": "",
	} {
		rt, refused := scheduleUsableRoute(id)
		got := ""
		if refused != nil {
			got = refused.Reason
		}
		if got != reason {
			t.Errorf("%s: reason %q, want %q", id, got, reason)
		}
		if _, checked := config.CheckRouteBilling(rt); checked != (id == "example-account") {
			t.Errorf("%s: the check loops use changed", id)
		}
	}
}

func TestStudioOffersNoScheduleOnAPaidDefaultLogin(t *testing.T) {
	home := scheduleHome(t)
	x := newScheduleAddTest(t)
	prepared := x.prepare(t, x.request())
	scheduleWriteSettings(t, home, schedulePaidKey)
	if res := x.confirm(t, prepared.ID, prepared.Form); res.Outcome == "done" {
		t.Fatalf("confirm %+v", res)
	}
	body := x.w.request(http.MethodGet, studioScheduleAddOptions, "", nil).Body.String()
	if strings.Contains(body, schedulePlantedValue) || !strings.Contains(body, "The route's declared billing does not match settings.json in ~/.claude.") {
		t.Fatalf("options %s", body)
	}
}
