package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testsessionpipe"
)

func TestSetupAddsItsSinkToTheRealSessionpipeProgram(t *testing.T) {
	lab := testsessionpipe.Start(t)
	asPersonOutsideBB(t)
	onTerminal(t, true)
	find := func(name string) (string, error) {
		if name == "sessionpipe" {
			return lab.Program, nil
		}
		return "", os.ErrNotExist
	}
	configFile := os.Getenv("SESSIONPIPE_CONFIG")
	before, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	setup := func() (events, out string) {
		code, dir, out, errOut := runObservedInit(t, "\nyes\n", find, "--session", lab.Session, "--name", "observed-example")
		if code != exitOK {
			t.Fatalf("exit %d: %s\n%s", code, errOut, out)
		}
		cfg, err := config.Load(filepath.Join(dir, config.FileName))
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Loop.Agent.Sessionpipe.EventsFile, out
	}

	if _, out := setup(); !strings.Contains(out, "already has a sink named looptender") {
		t.Errorf("sessionpipe %s: a sink of the same name for another file was not noticed:\n%s", lab.Version, out)
	}
	if after, err := os.ReadFile(configFile); err != nil || string(after) != string(before) {
		t.Errorf("sessionpipe %s: its configuration changed: %v", lab.Version, err)
	}

	if out, err := lab.Output(t.Context(), lab.Program, []string{"sink", "remove", "looptender"}); err != nil {
		t.Fatalf("the undo command: %v\n%s", err, out)
	}
	events, out := setup()
	if !strings.Contains(out, "sessionpipe lists the sink") {
		t.Fatalf("sessionpipe %s: the sink was not added:\n%s", lab.Version, out)
	}
	lab.EventsFile = events
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
}

func TestFinishAddsItsSinkToTheRealSessionpipeProgram(t *testing.T) {
	finishPerson(t)
	lab := testsessionpipe.Start(t)
	asPersonOutsideBB(t)
	onTerminal(t, true)
	find := func(name string) (string, error) {
		if name == "sessionpipe" {
			return lab.Program, nil
		}
		return "", os.ErrNotExist
	}
	if out, err := lab.Output(t.Context(), lab.Program, []string{"sink", "remove", "looptender"}); err != nil {
		t.Fatalf("removing the first sink: %v\n%s", err, out)
	}
	code, dir, _, errOut := runObservedInit(t, "", noCLI, "--non-interactive", "--session", lab.Session, "--name", "observed-example")
	if code != exitOK {
		t.Fatalf("setup: exit %d: %s", code, errOut)
	}
	r := &finishRig{standInSinks: &standInSinks{t: t, dir: t.TempDir()}, path: filepath.Join(dir, config.FileName)}
	var out, errs bytes.Buffer
	none := func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
		return nil, os.ErrNotExist
	}
	args := append([]string{"-c", r.path}, finishEverything(finishRepo(t))...)
	code = finishCommand(env{ctx: t.Context(), stdout: &out, stderr: &errs}, args, strings.NewReader("yes\n"), find, none)
	if runtime.GOOS == "windows" {
		listed, err := lab.Output(t.Context(), lab.Program, []string{"sink", "list", "--json"})
		if code != exitFailed || out.Len() != 0 || !strings.Contains(errs.String(), "finish does not run on Windows") || err != nil || strings.Contains(string(listed), `"looptender"`) {
			t.Fatalf("sessionpipe %s on Windows: exit %d: %s\n%s\nsinks: %s (%v)", lab.Version, code, errs.String(), out.String(), listed, err)
		}
		return
	}
	if enabled, lanes, _ := r.state(); code != exitOK || !enabled || !lanes || !strings.Contains(out.String(), "sessionpipe lists the sink") {
		t.Fatalf("sessionpipe %s: exit %d, on %v, lanes %v: %s\n%s", lab.Version, code, enabled, lanes, errs.String(), out.String())
	}
	lab.EventsFile = r.load().Loop.Agent.Sessionpipe.EventsFile
	lab.Step("SessionStart", map[string]any{"source": "startup"}, "session.started", 1)
}
