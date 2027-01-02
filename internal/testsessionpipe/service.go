package testsessionpipe

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const ServiceEnv = "LOOPTENDER_SESSIONPIPE_PROGRAM_SERVICE"

func (l *Lab) Run(args ...string) {
	l.t.Helper()
	l.must(args...)
}

func (l *Lab) ServiceAllowed() bool { return os.Getenv(ServiceEnv) != "" }

func (l *Lab) askStatus() string {
	out, _ := l.Output(l.t.Context(), l.Program, []string{"ask", "status"})
	return string(out)
}

func (l *Lab) StartService() (stop func()) {
	l.t.Helper()
	cli := filepath.Join(filepath.Dir(l.hook), "cli.js")
	if info, err := os.Stat(cli); err != nil || !info.Mode().IsRegular() {
		l.t.Fatalf("sessionpipe's own program was not found beside its hook program")
	}
	var log bytes.Buffer
	cmd := exec.CommandContext(context.WithoutCancel(l.t.Context()), l.node, cli, "control", "run")
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = l.env, l.work, &log, &log
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		l.t.Fatalf("sessionpipe control run: %v", err)
	}
	stopped := false
	stop = func() {
		l.t.Helper()
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		deadline := time.Now().Add(30 * time.Second)
		for strings.Contains(l.askStatus(), "daemon: running") {
			if time.Now().After(deadline) {
				l.t.Fatalf("sessionpipe %s: its control service still answers after it was stopped", l.Version)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	l.t.Cleanup(stop)
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(l.askStatus(), "daemon: running") {
		if time.Now().After(deadline) {
			stop()
			l.t.Fatalf("sessionpipe %s: its control service did not answer within 30s; it printed:\n%s", l.Version, log.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	return stop
}

func (l *Lab) SetAskingWithNoFolderAllowed(on bool) {
	l.t.Helper()
	file := filepath.Join(l.Home, ".config", "control.json")
	b, err := os.ReadFile(file)
	if err != nil {
		l.t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(b, &settings); err != nil {
		l.t.Fatal(err)
	}
	if folders, ok := settings["folders"].([]any); !ok || len(folders) != 0 {
		l.t.Fatalf("sessionpipe %s's control settings hold folders %v, want none, so that no ask can be delivered", l.Version, settings["folders"])
	}
	settings["ask"] = on
	want := "refused (ask_off)"
	if on {
		want = "refused (folder)"
	}
	if b, err = json.Marshal(settings); err != nil {
		l.t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		l.t.Fatal(err)
	}
	var said bytes.Buffer
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		said.Reset()
		ctx, cancel := context.WithTimeout(l.t.Context(), 30*time.Second)
		cmd := l.command(ctx, l.Program, []string{"ask", l.Session, "--quiet", "--text", "Fictional text"})
		cmd.Stderr = &said
		err := cmd.Run()
		cancel()
		if err != nil && strings.Contains(said.String(), want) {
			return
		}
		if err == nil || time.Now().After(deadline) {
			l.t.Fatalf("sessionpipe %s: its service was told asking is %v, and an ask ended as %v, want %q; it printed:\n%s", l.Version, on, err, want, said.String())
		}
	}
}
