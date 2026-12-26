//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func startUntilFirstCheck(t *testing.T, terminal bool, args ...string) []string {
	t.Helper()
	f := newFixture(t)
	t.Setenv("HOME", t.TempDir())
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.Save(cfg.Loop.StateDir, control.File{Completed: true}); err != nil {
		t.Fatal(err)
	}
	var out lockedBuffer
	var stdout io.Writer = &out
	if terminal {
		master, slave, err := pty.Open()
		if err != nil {
			t.Skipf("no pseudo-terminal: %v", err)
		}
		t.Cleanup(func() { master.Close(); slave.Close() })
		go func() { _, _ = io.Copy(&out, master) }()
		stdout = slave
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() {
		done <- startCommand(env{ctx, stdout, os.Stderr}, append(args, "-c", f.cfg), nil)
	}()
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(out.String(), "completed") || !strings.HasSuffix(out.String(), "\n") || strings.Count(out.String(), "\n") < 2 || !strings.Contains(out.String()[strings.Index(out.String(), "\n"):], "completed") {
		if time.Now().After(deadline) {
			t.Fatalf("no check printed:\n%s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if code := <-done; code != exitOK {
		t.Fatalf("exit %d", code)
	}
	return strings.Split(strings.TrimSpace(strings.ReplaceAll(out.String(), "\r\n", "\n")), "\n")
}

func TestStartForegroundPrintsPlainLinesOnATerminal(t *testing.T) {
	got := startUntilFirstCheck(t, true, "--foreground")
	if len(got) < 3 || got[1] != checkLinesIntro || strings.Contains(got[2], "{") || !strings.HasSuffix(got[2], "Press Ctrl-C to end this command.") {
		t.Fatalf("%q", got)
	}
}

func TestStartForegroundKeepsJSONElsewhereAndWhenAsked(t *testing.T) {
	for name, run := range map[string]func(*testing.T) []string{
		"not a terminal": func(t *testing.T) []string { return startUntilFirstCheck(t, false, "--foreground") },
		"--json on a terminal": func(t *testing.T) []string {
			return startUntilFirstCheck(t, true, "--foreground", "--json")
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := run(t)
			var check map[string]any
			if len(got) < 2 || !strings.HasPrefix(got[0], "started example-loop in foreground; control: completed") || json.Unmarshal([]byte(got[1]), &check) != nil || check["reason"] != "completed" {
				t.Fatalf("%q", got)
			}
		})
	}
}
