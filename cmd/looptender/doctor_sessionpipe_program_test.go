package main

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/capability"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testsessionpipe"
)

func TestDoctorReadsTheRealSessionpipeProgram(t *testing.T) {
	lab := testsessionpipe.Start(t)
	rec, _ := capability.TestedVersionsFor(config.SessionpipeAdapter)
	if len(rec.Inspected) == 0 {
		t.Fatal("the sessionpipe tested-versions entry names no inspected version")
	}
	if newest := rec.Inspected[len(rec.Inspected)-1]; lab.Version != newest {
		t.Errorf("this program is sessionpipe %s; the newest version on record is %s: run the pinned version, or record this one once every real-program test passes against it", lab.Version, newest)
	}
	run := func(ctx context.Context, cli string, args []string, _ map[string]string, _ string) ([]byte, error) {
		return lab.Output(ctx, cli, args)
	}
	target := &config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, CLI: lab.Program, Send: config.SessionpipeSendWakeOnly}
	checks := func() map[string]doctorCheck {
		var r doctorReport
		doctorSessionpipe(t.Context(), &r, "agent.primary", target, false, time.Minute, run)
		out := map[string]doctorCheck{}
		for _, c := range r.Checks {
			out[strings.TrimPrefix(c.ID, "agent.primary.")] = c
		}
		return out
	}
	expect := func(got map[string]doctorCheck, step, status, words string) {
		t.Helper()
		c, ok := got[step]
		if !ok || c.Status != status || !strings.Contains(c.Message, words) {
			t.Errorf("sessionpipe %s: check %s is [%s] %q (present %v), want [%s] with %q", lab.Version, step, c.Status, c.Message, ok, status, words)
		}
	}
	before := checks()
	expect(before, "cli", "ok", "resolves")
	expect(before, "version", "ok", "sessionpipe "+lab.Version+" ")
	expect(before, "hooks", "ok", "hooks for claude-code are current")
	expect(before, "send", "error", "asking is off in sessionpipe")
	expect(before, "sink", "ok", "tier-0 sessionpipe file sink writes the events file")
	expect(before, "pool", "ok", "pool is off")
	expect(before, "events_file", "warning", "has not written the events file yet")
	expect(before, "next", "error", "(send)")

	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
	after := checks()
	expect(after, "sink", "ok", "tier-0 sessionpipe file sink writes the events file")
	if c := after["events_file"]; strings.Contains(c.Message, "has not written") || c.Status == "error" {
		t.Errorf("sessionpipe %s on %s: after the session's first event the events file check is [%s] %q", lab.Version, runtime.GOOS, c.Status, c.Message)
	}
}

func TestDoctorReadsTheRealTierOneSink(t *testing.T) {
	lab := testsessionpipe.Start(t)
	limits := lab.AddLimitsSink()
	run := func(ctx context.Context, cli string, args []string, _ map[string]string, _ string) ([]byte, error) {
		return lab.Output(ctx, cli, args)
	}
	target := &config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, LimitsFile: limits, CLI: lab.Program}
	var r doctorReport
	doctorSessionpipe(t.Context(), &r, "agent.primary", target, false, time.Minute, run)
	got := map[string]doctorCheck{}
	for _, c := range r.Checks {
		got[strings.TrimPrefix(c.ID, "agent.primary.")] = c
	}
	for step, want := range map[string][2]string{
		"sink":        {"ok", "tier-0 sessionpipe file sink writes the events file"},
		"limits_sink": {"ok", "tier-1 sessionpipe file sink writes the limits file"},
	} {
		if c, ok := got[step]; !ok || c.Status != want[0] || !strings.Contains(c.Message, want[1]) {
			t.Errorf("sessionpipe %s: check %s is [%s] %q (present %v), want [%s] with %q", lab.Version, step, c.Status, c.Message, ok, want[0], want[1])
		}
	}
	if runtime.GOOS != "windows" {
		if c := got["limits"]; c.Status != "ok" {
			t.Errorf("sessionpipe %s: a limits file created private is [%s] %q", lab.Version, c.Status, c.Message)
		}
	}
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(limits)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("sessionpipe %s changed the limits file's mode to %o when it wrote to it; a file created private must stay private", lab.Version, info.Mode().Perm())
		}
	}
}

func TestDoctorReadsEachAskAndPoolStateOfTheRealSessionpipeProgram(t *testing.T) {
	lab := testsessionpipe.Start(t)
	run := func(ctx context.Context, cli string, args []string, _ map[string]string, _ string) ([]byte, error) {
		return lab.Output(ctx, cli, args)
	}
	target := &config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile, CLI: lab.Program, Send: config.SessionpipeSendWakeOnly}
	expect := func(state, step, status, words string) {
		t.Helper()
		var r doctorReport
		doctorSessionpipe(t.Context(), &r, "agent.primary", target, false, time.Minute, run)
		for _, c := range r.Checks {
			if c.ID != "agent.primary."+step {
				continue
			}
			if c.Status != status || !strings.Contains(c.Message, words) {
				t.Errorf("sessionpipe %s, %s: check %s is [%s] %q, want [%s] with %q", lab.Version, state, step, c.Status, c.Message, status, words)
			}
			return
		}
		t.Errorf("sessionpipe %s, %s: no %s check", lab.Version, state, step)
	}

	expect("a new home", "send", "error", "asking is off in sessionpipe")
	expect("a new home", "pool", "ok", "pool is off")

	lab.Run("ask", "on", "--no-service")
	expect("asking on, no service", "send", "error", "background service is not running")
	expect("asking on, no service", "pool", "ok", "pool is off")

	if !lab.ServiceAllowed() {
		if os.Getenv(testsessionpipe.RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is not, so the states that need sessionpipe's control service were not checked", testsessionpipe.RequiredEnv, testsessionpipe.ServiceEnv)
		}
		t.Logf("set %s to also run sessionpipe's control service in the scratch home; it looks for agent programs in this computer's usual folders", testsessionpipe.ServiceEnv)
		return
	}
	stop := lab.StartService()
	expect("asking on, service running", "send", "ok", "Wakes are on")
	expect("asking on, service running", "pool", "ok", "pool is off")

	lab.Run("pool", "on")
	expect("pool on with no account", "send", "ok", "Wakes are on")
	expect("pool on with no account", "pool", "warning", "has no enabled accounts")

	stop()
	expect("pool on, service stopped", "send", "error", "background service is not running")
	expect("pool on, service stopped", "pool", "error", "its listener is down")
}
