package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testsessionpipe"
)

func TestRealProgramSessionThatEndsAndStartsAgain(t *testing.T) {
	lab := testsessionpipe.Start(t)
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
	t.Setenv("BB_THREAD_ID", "")
	dir := t.TempDir()
	t.Setenv(registryDirEnv, filepath.Join(dir, "registry"))
	t.Setenv(session.DirEnv, filepath.Join(dir, "sessions"))
	cfg := filepath.Join(dir, "looptender.yaml")
	body := "version: 1\nloop:\n  name: example-reopened\n  state_dir: state\n  adapter: sessionpipe\n  sessionpipe:\n    session: " + lab.Session + "\n    events_file: '" + strings.ReplaceAll(lab.EventsFile, "'", "''") + "'\n"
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
	check := func(want string) {
		t.Helper()
		if out := command("tick"); !strings.Contains(out, want) {
			t.Fatalf("sessionpipe %s: the check printed %s, want it to contain %s", lab.Version, out, want)
		}
	}
	summary := func(want string) {
		t.Helper()
		out := command("status")
		if first, _, _ := strings.Cut(out, "\n"); !strings.Contains(first, want) {
			t.Fatalf("sessionpipe %s: status begins %q, want it to contain %q", lab.Version, first, want)
		}
	}
	record := filepath.Join(dir, "state", "targets", state.Primary, sessionpipe.ReadStateFile)
	session := func(status, words string) {
		t.Helper()
		before, _ := os.ReadFile(record)
		var out, errOut bytes.Buffer
		run(context.Background(), []string{"doctor", "--json", "--offline", "-c", cfg}, &out, &errOut)
		var report struct {
			Checks []doctorCheck `json:"checks"`
		}
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatalf("doctor --json: %v: %s %s", err, out.String(), errOut.String())
		}
		var got doctorCheck
		for _, c := range report.Checks {
			if c.ID == "agent.primary.session" {
				got = c
			}
		}
		if got.Status != status || !strings.Contains(got.Message, words) {
			t.Fatalf("sessionpipe %s: doctor's session check is [%s] %q, want [%s] with %q", lab.Version, got.Status, got.Message, status, words)
		}
		if after, _ := os.ReadFile(record); !bytes.Equal(before, after) {
			t.Fatalf("doctor changed the reader's record from %s to %s", before, after)
		}
	}

	command("enable")
	check(`"state":"idle"`)
	session("ok", "reads between turns now")

	lab.Step("SessionEnd", map[string]any{"reason": "other"}, "session.ended", 1)
	session("warning", "The next check holds the loop")
	check(`"action":"await_user"`)
	summary("awaiting user")
	session("warning", "has ended and has not started again, and the loop is held")

	lab.Step("SessionStart", map[string]any{"source": "resume"}, "session.started", 2)
	check(`"state":"not observed"`)
	summary("awaiting user")
	session("warning", "reads between turns now, but the loop is held for a person")

	command("resume")
	check(`"state":"idle"`)
	summary("enabled; between turns")
	lab.Step("UserPromptSubmit", map[string]any{"prompt": testsessionpipe.Prompt, "permission_mode": "default"}, "turn.started", 1)
	check(`"state":"active"`)
	summary("enabled; working")
	session("ok", "reads working now")
}
