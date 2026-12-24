package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/schedule"
)

const defaultLoginCheck = "agent.primary.default_login"

func defaultLoginFixture(t *testing.T, env map[string]any) (*doctorFixture, string) {
	t.Helper()
	home := scheduleHome(t)
	f := newDoctorFixture(t)
	delete(f.loop, "bb")
	f.loop["adapter"], f.loop["provider"] = "claude", "claude-code"
	f.loop["claude"] = map[string]any{"cli": f.executable, "workdir": f.root, "env": env}
	f.save(t)
	if err := os.MkdirAll(f.state, 0o700); err != nil {
		t.Fatal(err)
	}
	return f, home
}

func startFixtureSupervisor(t *testing.T, f *doctorFixture, note bool) {
	t.Helper()
	s, err := daemoninfo.Start(f.state, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if note {
		noteClaudeFolder(s)
	}
}

func defaultLoginChecks(t *testing.T, f *doctorFixture, extra ...string) (int, []doctorCheck) {
	t.Helper()
	code, r, out := f.run(t, func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
		return nil, context.Canceled
	}, extra...)
	if strings.Contains(out, schedulePlantedValue) {
		t.Fatal("doctor printed a value from the settings file")
	}
	var got []doctorCheck
	for _, c := range r.Checks {
		if strings.HasSuffix(c.ID, ".default_login") {
			got = append(got, c)
		}
	}
	return code, got
}

func unsetClaudeFolder(t *testing.T) {
	t.Helper()
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorChecksTheDefaultLoginTheSupervisorUses(t *testing.T) {
	inherit := func(settings string) func(*testing.T, string) {
		return func(t *testing.T, _ string) {
			dir := t.TempDir()
			scheduleWriteSettings(t, dir, settings)
			t.Setenv("CLAUDE_CONFIG_DIR", dir)
		}
	}
	write := func(settings string) func(*testing.T, string) {
		return func(t *testing.T, home string) { scheduleWriteSettings(t, home, settings) }
	}
	for name, tc := range map[string]struct {
		env          map[string]any
		before       func(*testing.T, string)
		after        func(*testing.T, string)
		status, text string
	}{
		"key helper":           {before: write(schedulePaidHelper), status: "warning", text: "does not match settings.json in ~/.claude. Its turns may be billed per use."},
		"key":                  {before: write(schedulePaidKey), status: "warning", text: "does not match settings.json in ~/.claude."},
		"endpoint":             {before: write(scheduleLocalEndpoint), status: "warning", text: "does not match settings.json in ~/.claude."},
		"unreadable":           {before: write("{"), status: "warning", text: "cannot read settings.json in ~/.claude"},
		"no folder":            {},
		"plain settings":       {before: write(`{"model":"example-model"}`)},
		"variable in both":     {before: inherit(schedulePaidHelper), status: "warning", text: "settings.json in the folder CLAUDE_CONFIG_DIR names"},
		"variable, plain file": {before: inherit("{}")},
		"paid folder only in the shell": {
			after: inherit(schedulePaidHelper),
		},
		"paid folder only in the supervisor": {
			before: inherit(schedulePaidHelper), after: func(t *testing.T, _ string) { unsetClaudeFolder(t) },
			status: "unavailable", text: "The running supervisor uses another folder than this shell does",
		},
		"supervisor's variable is relative": {
			before: func(t *testing.T, _ string) { t.Setenv("CLAUDE_CONFIG_DIR", "example-relative") }, after: func(t *testing.T, _ string) { unsetClaudeFolder(t) },
			status: "warning", text: "The running supervisor's CLAUDE_CONFIG_DIR is empty or not an absolute path",
		},
		"route env blanks the variable": {env: map[string]any{"CLAUDE_CONFIG_DIR": ""}, status: "warning", text: "The route's env sets CLAUDE_CONFIG_DIR to an empty value"},
	} {
		t.Run(name, func(t *testing.T) {
			f, home := defaultLoginFixture(t, tc.env)
			if tc.before != nil {
				tc.before(t, home)
			}
			startFixtureSupervisor(t, f, true)
			if tc.after != nil {
				tc.after(t, home)
			}
			code, got := defaultLoginChecks(t, f)
			if tc.status == "" {
				if len(got) != 0 {
					t.Fatalf("checks %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].ID != defaultLoginCheck || got[0].Status != tc.status || got[0].Fix == "" || !strings.Contains(got[0].Message, tc.text) || !strings.Contains(got[0].Message, "Loop example-loop: route primary ") {
				t.Fatalf("checks %+v", got)
			}
			if code != exitOK {
				t.Fatalf("doctor exited %d for a warning", code)
			}
		})
	}
}

func TestDoctorSaysWhenItCannotTellTheSupervisorsFolder(t *testing.T) {
	for name, tc := range map[string]struct {
		supervisor bool
		args       []string
		text       string
	}{
		"no supervisor": {false, nil, "No running supervisor answered, so doctor cannot tell"},
		"older build":   {true, nil, "build does not report which folder that is"},
		"offline":       {true, []string{"--offline"}, "With --offline, doctor did not ask"},
	} {
		t.Run(name, func(t *testing.T) {
			f, home := defaultLoginFixture(t, nil)
			if tc.supervisor {
				startFixtureSupervisor(t, f, false)
			}
			_, got := defaultLoginChecks(t, f, tc.args...)
			if len(got) != 1 || got[0].Status != "unavailable" || !strings.Contains(got[0].Message, tc.text) {
				t.Fatalf("nothing paid: %+v", got)
			}
			scheduleWriteSettings(t, home, schedulePaidHelper)
			_, got = defaultLoginChecks(t, f, tc.args...)
			if len(got) != 1 || got[0].Status != "warning" || !strings.Contains(got[0].Message, tc.text) || !strings.Contains(got[0].Message, "the folder a check started from this shell would use") {
				t.Fatalf("paid: %+v", got)
			}
		})
	}
}

func TestDoctorGroupsRoutesOnOneDefaultFolder(t *testing.T) {
	scheduleWriteSettings(t, scheduleHome(t), schedulePaidHelper)
	other := t.TempDir()
	name := "HOME"
	if os.Getenv("USERPROFILE") != "" && filepath.Separator == '\\' {
		name = "USERPROFILE"
	}
	scheduleWriteSettings(t, filepath.Join(other, ".claude"), "{")
	claude := func(env map[string]string) config.Agent {
		return config.Agent{Provider: "claude-code", Claude: &config.Claude{Env: env}}
	}
	dir := t.TempDir()
	s, err := daemoninfo.Start(dir, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	noteClaudeFolder(s)
	r := doctorReport{Loop: "example-loop"}
	doctorDefaultLogins(&r, []loopRoute{
		{"primary", claude(nil)},
		{"example-second", claude(map[string]string{"EXAMPLE": "1"})},
		{"example-home", claude(map[string]string{name: other})},
		{"example-account", claude(map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()})},
		{"example-codex", config.Agent{Provider: "codex", Codex: &config.Codex{}}},
		{"example-thread", config.Agent{Provider: "claude-code", BB: &config.BB{Thread: "thr_example"}}},
		{"example-codex-thread", config.Agent{Provider: "codex", BB: &config.BB{Thread: "thr_example"}}},
	}, inspectDaemon(context.Background(), dir, "example-build", false))
	if len(r.Checks) != 3 {
		t.Fatalf("checks %+v", r.Checks)
	}
	for i, want := range []struct{ id, status, text string }{
		{defaultLoginCheck, "warning", "each of routes primary, example-second names no account folder"},
		{"agent.example-home.default_login", "warning", "in the home folder the route's env sets"},
		{"agent.example-thread.default_login", "unavailable", "gets its Claude Code folder from BB's environment"},
	} {
		if c := r.Checks[i]; c.ID != want.id || c.Status != want.status || !strings.Contains(c.Message, want.text) {
			t.Errorf("check %+v, want %+v", c, want)
		}
	}
	for _, c := range r.Checks {
		if strings.Contains(c.Message+c.Fix, schedulePlantedValue) || strings.Contains(c.Message+c.Fix, other) {
			t.Errorf("check shows a value or a path: %+v", c)
		}
	}
}

func TestAPaidDefaultLoginChangesNothingButDoctorsWarning(t *testing.T) {
	observe := func(settings string) (string, int, bool) {
		f, home := defaultLoginFixture(t, nil)
		if settings != "" {
			scheduleWriteSettings(t, home, settings)
		}
		code, out, errOut := runValidate(t, f)
		cfg, err := config.Load(f.config)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.RouteList.Skipped) != 0 {
			t.Fatalf("a route was left out: %+v", cfg.RouteList.Skipped)
		}
		if _, checked := config.CheckAccountBilling(cfg.Loop.Agent); checked {
			t.Fatal("the check loops use changed")
		}
		var o, e bytes.Buffer
		run(context.Background(), []string{"status", "-c", f.config, "--json"}, &o, &e)
		var st statusOut
		if err := json.Unmarshal(o.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		if st.FirstRouteBilling != nil || len(st.BillingLeftOut) != 0 {
			t.Fatalf("status: %+v %+v", st.FirstRouteBilling, st.BillingLeftOut)
		}
		before := f.stateFiles(t)
		_, checks := defaultLoginChecks(t, f)
		if after := f.stateFiles(t); len(after) != len(before) {
			t.Fatalf("doctor wrote state: %v", after)
		}
		warned := len(checks) == 1 && checks[0].Status == "warning"
		return strings.ReplaceAll(out+errOut, f.root, ""), code, warned
	}
	plain, plainCode, plainWarned := observe("")
	paid, paidCode, paidWarned := observe(schedulePaidHelper)
	if plainCode != exitOK || paidCode != plainCode || paid != plain || plainWarned || !paidWarned {
		t.Fatalf("validate %d %q, then %d %q; warned %v %v", plainCode, plain, paidCode, paid, plainWarned, paidWarned)
	}
}

func TestDoctorAndSchedulesAgreeAboutTheDefaultLogin(t *testing.T) {
	for name, settings := range map[string]string{"helper": schedulePaidHelper, "key": schedulePaidKey, "endpoint": scheduleLocalEndpoint, "broken": "{", "plain": "{}"} {
		t.Run(name, func(t *testing.T) {
			home := scheduleHome(t)
			scheduleWriteSettings(t, home, settings)
			refused := scheduleDefaultLoginProblem(config.Route{ID: "example-large", Provider: "claude-code"})
			problem := defaultLoginProblemIn(home, defaultLoginFile(false), "")
			if (refused == nil) != (problem == nil) {
				t.Fatalf("schedule %+v, doctor %+v", refused, problem)
			}
			if refused != nil && (refused.Reason != problem.reason || !strings.HasSuffix(refused.Text, problem.text+" "+problem.fix)) {
				t.Fatalf("schedule %+v, doctor %+v", refused, problem)
			}
			if name == "broken" && refused.Reason != schedule.ReasonRouteBillingUnreadable {
				t.Fatalf("reason %q", refused.Reason)
			}
		})
	}
}
