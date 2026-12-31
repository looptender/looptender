package testsessionpipe

import (
	"bytes"
	"context"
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
