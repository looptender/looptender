package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/testsessionpipe"
)

func TestAWakeSetupIsRefusedByTheRealSessionpipeProgramUntilBothStepsAreDone(t *testing.T) {
	onTerminal(t, true)
	standIn := testsessionpipe.BuildStandIn(t)
	lab := testsessionpipe.StartFor(t, testsessionpipe.StandInHarness, testsessionpipe.SessionID)
	if !lab.ServiceAllowed() {
		if os.Getenv(testsessionpipe.RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is not, so the refusals of a wake setup were not checked", testsessionpipe.RequiredEnv, testsessionpipe.ServiceEnv)
		}
		t.Skipf("set %s to run sessionpipe's control service in the scratch home and have it refuse a wake", testsessionpipe.ServiceEnv)
	}
	standIn.Join(lab)
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv("PATH", filepath.Dir(lab.Program)+string(os.PathListSeparator)+os.Getenv("PATH"))
	scratch := t.TempDir()
	t.Setenv(registryDirEnv, filepath.Join(scratch, "registry"))
	t.Setenv(session.DirEnv, filepath.Join(scratch, "sessions"))
	dir := filepath.Join(scratch, "setup")
	var stdout, stderr bytes.Buffer
	e := env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}
	if code := setupLoop(e, []string{"--agent", "sessionpipe", "--session", lab.Session, "--name", "observed-example", "--events-file", lab.EventsFile, "--directory", dir,
		"--wake-when-idle", "--task", "Fictional task: carry on with the example", "--max-sends", "3"}, strings.NewReader("yes\n"), noCLI); code != exitOK {
		t.Fatalf("setup exit %d: %s", code, stderr.String())
	}
	cfg := filepath.Join(dir, config.FileName)
	command := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(context.Background(), append(args, "-c", cfg), &out, &errOut); code != exitOK {
			t.Fatalf("%s exit %d: %s %s", args[0], code, out.String(), errOut.String())
		}
		return out.String()
	}
	refused := func(when, code string) {
		t.Helper()
		command("tick")
		held := command("tick")
		if status := command("status"); !strings.Contains(status, "last wake refused: "+code+",") || !strings.Contains(held, "last wake refused: "+code+",") {
			t.Fatalf("sessionpipe %s, %s: the next check printed %s and status\n%s\nwant the wake refused as %s", lab.Version, when, held, status, code)
		}
	}
	command("enable")
	lab.Run("ask", "on", "--no-service")
	lab.Run("control", "folders", "remove", lab.Work)
	lab.StartService()
	lab.SetAskingWithNoFolderAllowed(false)
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
	refused("asking off", "ask_off")

	lab.SetAskingWithNoFolderAllowed(true)
	lab.Step("UserPromptSubmit", map[string]any{"prompt": testsessionpipe.Prompt}, "turn.started", 1)
	lab.Step("Stop", map[string]any{"stop_hook_active": false}, "turn.ended", 1)
	refused("asking on, the folder not allowed", "folder")

	if got := standIn.Received(); len(got) != 0 {
		t.Fatalf("the stand-in agent received %+v, want nothing delivered", got)
	}
	if types := lab.Types(); !slices.Equal(types, []string{"session.started", "turn.started", "turn.ended"}) {
		t.Errorf("the session's events are %v, want only those of the test's own hooks", types)
	}
}
