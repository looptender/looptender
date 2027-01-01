//go:build unix

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

func TestDaemonWaitEndsSoonAfterAProcessTurn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		every time.Duration
		ctl   control.File
		wakes bool
	}{
		{"on", 20 * time.Millisecond, control.File{Enabled: true}, true},
		{"turned off", 0, control.File{Enabled: true}, false},
		{"paused", 20 * time.Millisecond, control.File{Enabled: true, Paused: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, files := t.TempDir(), t.TempDir()
			if err := control.Save(dir, tc.ctl); err != nil {
				t.Fatal(err)
			}
			if err := state.Save(dir, state.File{CheckedAt: time.Now().Add(-time.Minute), LastState: "active"}); err != nil {
				t.Fatal(err)
			}
			status := filepath.Join(files, "status.sh")
			testexec.Script(t, status, "#!/bin/sh\necho x >> '"+files+"/reads'\nif [ $(wc -l < '"+files+"/reads') -lt 3 ]; then echo '{\"state\":\"active\"}'; else echo '{\"state\":\"idle\"}'; fi\n")
			cfg := &config.Config{Loop: config.Loop{Name: "example-loop", StateDir: dir, Agent: config.Agent{Adapter: "process", Process: &config.Process{
				StatusCommand: []string{status}, ResumeCommand: []string{"example-resume"}, TurnEndPoll: &config.Duration{Duration: tc.every}}}}}
			cfg.Loop.Daemon.Interval.Duration = time.Hour
			cfg.Loop.Daemon.ControlPoll.Duration = 5 * time.Millisecond
			limit := 20 * time.Second
			if !tc.wakes {
				limit = 700 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			if got := waitForNext(ctx, cfg, waitSignature(dir), nil); got != tc.wakes {
				t.Fatalf("woke %v", got)
			}
			if _, err := os.Stat(filepath.Join(files, "reads")); (err == nil) != tc.wakes {
				t.Fatalf("status command: %v", err)
			}
		})
	}
}

func TestSmolvmStatusTellsTheEndOfATurnAndTheFinishedFile(t *testing.T) {
	published, err := os.ReadFile("../../examples/smolvm/status.sh")
	if err != nil {
		t.Fatal(err)
	}
	ended := regexp.MustCompile(`"endedSecondsAgo":(4[0-9]|5[0-9])}`)
	for _, tc := range []struct {
		name, exit string
		finished   bool
		want       string
	}{
		{"ended", "0", false, `{"state":"idle",AGO`},
		{"failed", "1", false, `{"state":"error","errorClass":"unknown",AGO`},
		{"finished", "0", true, `{"state":"idle","awaitingInput":true,AGO`},
		{"finished, last turn failed", "1", true, `{"state":"idle","awaitingInput":true,AGO`},
		{"finished file while the turn runs", "", true, `{"state":"active"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, bin := t.TempDir(), t.TempDir()
			script := strings.ReplaceAll(string(published), "/work/", work+"/")
			script = strings.ReplaceAll(script, "/proc/sys/kernel/random/boot_id", work+"/boot_id")
			files := map[string]string{"turn.sh": "", "boot_id": "example-boot\n", "turn/boot": "example-boot\n", "turn/pid": "PID"}
			if tc.exit != "" {
				files["turn/exit"] = tc.exit + "\n"
			}
			if tc.finished {
				files["project/FINISHED"] = "done\n"
			}
			for name, text := range files {
				path := filepath.Join(work, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if text == "PID" {
					text = "$$"
					script = strings.Replace(script, `$(cat pid)`, text, 1)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.exit != "" {
				at := time.Now().Add(-42 * time.Second)
				if err := os.Chtimes(filepath.Join(work, "turn", "exit"), at, at); err != nil {
					t.Fatal(err)
				}
			}
			testexec.Script(t, filepath.Join(bin, "smolvm"), "#!/bin/sh\ncase \"$*\" in\n*'machine status'*) printf '{\\n  \"state\": \"running\"\\n}\\n' ;;\n*) while [ \"$1\" != -- ]; do shift; done; shift; exec \"$@\" ;;\nesac\n")
			if runtime.GOOS == "darwin" {
				testexec.Script(t, filepath.Join(bin, "stat"), "#!/bin/sh\nexec /usr/bin/stat -f %m \"$3\"\n")
			}
			path := filepath.Join(bin, "status.sh")
			if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", path, "example-agent")
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if got := ended.ReplaceAllString(strings.TrimSpace(string(out)), "AGO"); err != nil || got != tc.want {
				t.Fatalf("got %s %v, want %s", out, err, tc.want)
			}
		})
	}
}
