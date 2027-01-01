package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/testsessionpipe"
)

func TestACheckWakesAnIdleSessionThroughTheRealSessionpipeProgram(t *testing.T) {
	standIn := testsessionpipe.BuildStandIn(t)
	lab := testsessionpipe.StartFor(t, testsessionpipe.StandInHarness, testsessionpipe.SessionID)
	if !lab.ServiceAllowed() {
		if os.Getenv(testsessionpipe.RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is not, so a check that wakes a session through sessionpipe's control service was not run", testsessionpipe.RequiredEnv, testsessionpipe.ServiceEnv)
		}
		t.Skipf("set %s to run sessionpipe's control service in the scratch home and wake a session through it", testsessionpipe.ServiceEnv)
	}
	standIn.Join(lab)
	lab.Run("ask", "on", "--no-service")
	lab.StartService()
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)

	t.Setenv("BB_THREAD_ID", "")
	dir := t.TempDir()
	t.Setenv(registryDirEnv, filepath.Join(dir, "registry"))
	t.Setenv(session.DirEnv, filepath.Join(dir, "sessions"))
	const task = "Fictional task: carry on with the example"
	cfg := filepath.Join(dir, "looptender.yaml")
	body := "version: 1\nloop:\n  name: example-woken\n  state_dir: state\n  adapter: sessionpipe\n  prompt: \"" + task + "\"\n  limits: {max_sends: 3}\n  sessionpipe:\n    session: " + lab.Session + "\n    events_file: " + yamlQuote(lab.EventsFile) + "\n    cli: " + yamlQuote(lab.Program) + "\n    send: wake_only\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(context.Background(), append(args, "-c", cfg), &out, &errOut); code != exitOK {
			t.Fatalf("%s exit %d: %s %s", args[0], code, out.String(), errOut.String())
		}
		return out.String()
	}
	line := func(status, name string) string {
		for _, l := range strings.Split(status, "\n") {
			if strings.HasPrefix(l, name) {
				return l
			}
		}
		return ""
	}
	command("enable")
	release := standIn.Hold()
	tick := command("tick")
	standIn.WaitForTurns(1)
	got := standIn.Received()
	if len(got) != 1 || got[0].Thread != lab.ID || !strings.Contains(got[0].Prompt, task) {
		t.Fatalf("after one check the stand-in agent received %+v, want one turn for session %s that carries the task; the check printed %s", got, lab.ID, tick)
	}
	during := command("status")
	if wake := line(during, "wake:"); !strings.Contains(wake, "since") {
		t.Errorf("while the stand-in agent answers, status has the wake line %q, want one that says since when; status:\n%s", wake, during)
	}
	again := command("tick")
	if n := len(standIn.Received()); n != 1 {
		t.Errorf("a second check while the wake is answered started %d turns, want it to send nothing; it printed %s", n-1, again)
	}
	release()
	for until := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
		after := command("status")
		if line(after, "wake:") == "" {
			if sent := line(after, "last send attempt:"); sent == "" || strings.Contains(sent, "never") {
				t.Errorf("after the answer, status says %q, want the time of the wake", sent)
			}
			break
		}
		if time.Now().After(until) {
			t.Fatalf("a minute after the stand-in agent answered, status still has %q", line(after, "wake:"))
		}
	}
}

func yamlQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
