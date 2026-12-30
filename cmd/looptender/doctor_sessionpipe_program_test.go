package main

import (
	"context"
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
