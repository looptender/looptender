//go:build unix

package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/testexec"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupBBPushCommand(t *testing.T, f *fixture) (string, string) {
	t.Helper()
	cli := filepath.Join(f.dir, "push-fixture")
	log := filepath.Join(f.dir, "push-sends")
	t.Setenv("EXAMPLE_PUSH_LOG", log)
	t.Setenv("EXAMPLE_PUSH_STATE", filepath.Join(f.dir, "state"))
	t.Setenv("BB_CLI", cli)
	testexec.Script(t, cli, `#!/bin/sh
case "$1 $2" in
 'thread show') printf '%s\n' '{"thread":{"id":"thr_primary","projectId":"proj_example","environmentId":"env_example","archivedAt":null,"deletedAt":null},"environment":{"id":"env_example","projectId":"proj_example","hostId":"host_example"}}';;
 'push-notifications thread') printf '%s\n' '{"threadId":"thr_primary","own":"inherit","effective":"all","source":"global"}';;
 'push-notifications send')
  grep -q 'attempt_started' "$EXAMPLE_PUSH_STATE/deliveries.json" || exit 91
  grep -Eq '"(completed|awaitingUser)"[[:space:]]*:[[:space:]]*true' "$EXAMPLE_PUSH_STATE/control.json" || exit 92
  printf 'send\n' >> "$EXAMPLE_PUSH_LOG"
  if [ -f "$EXAMPLE_PUSH_LOG.fail" ]; then exit 1; fi
  if [ -n "$EXAMPLE_PUSH_CRASH_CHILD" ]; then kill -KILL "$PPID"; exit 1; fi
  printf '%s\n' '{"ok":true,"channels":["desktop"]}';;
 *) exit 90;;
esac
`)
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	newReport := fmt.Sprintf("  report:\n    format: bb-push\n    bb_push: {cli: %q, thread: thr_primary, project: proj_example, environment: env_example, host: host_example}\n", cli)
	write(t, f.cfg, strings.Replace(string(b), "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n", newReport, 1), 0600)
	return log, cli
}
func TestBBPushCommandCompletionAndAwaitUserReentry(t *testing.T) {
	for _, command := range []string{"complete", "await-user"} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fail=%v", command, fail), func(t *testing.T) {
				f := newFixture(t)
				log, _ := setupBBPushCommand(t, f)
				if fail {
					write(t, log+".fail", "", 0600)
				}
				for i := 0; i < 2; i++ {
					if code, _, errs := f.run(command, "--note", "fictional private note"); code != 0 {
						t.Fatal(errs)
					}
				}
				b, _ := os.ReadFile(log)
				if string(b) != "send\n" {
					t.Fatalf("expected one attempt: %q", b)
				}
				cfg, err := config.Load(f.cfg)
				if err != nil {
					t.Fatal(err)
				}
				ctl, err := control.Load(cfg.Loop.StateDir)
				if err != nil || (!ctl.Completed && !ctl.AwaitingUser) {
					t.Fatalf("hold lost: %+v %v", ctl, err)
				}
				h, err := report.LoadDeliveries(cfg.Loop.StateDir)
				if err != nil || len(h.Records) != 1 || report.DeliveryAccepted(h.Records[0]) == fail {
					t.Fatalf("%+v %v", h, err)
				}
				if code, _, errs := f.run("resume"); code != 0 {
					t.Fatal(errs)
				}
				if code, _, errs := f.run(command); code != 0 {
					t.Fatal(errs)
				}
				b, _ = os.ReadFile(log)
				if string(b) != "send\nsend\n" {
					t.Fatalf("new episode not delivered: %q", b)
				}
				if f.hooks.types() != "" {
					t.Fatal("legacy destination also sent")
				}
			})
		}
	}
}
func TestBBPushCommandHistoryFailurePreservesHold(t *testing.T) {
	f := newFixture(t)
	log, _ := setupBBPushCommand(t, f)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(cfg.Loop.StateDir, 0700)
	write(t, filepath.Join(cfg.Loop.StateDir, report.DeliveryFile), "corrupt", 0600)
	for i := 0; i < 2; i++ {
		if code, _, errs := f.run("await-user"); code != 0 {
			t.Fatal(errs)
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("sent without history")
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil || !ctl.AwaitingUser {
		t.Fatal("original hold lost")
	}
}

// The script may kill only this explicitly spawned test child, never the main
// test process. It exits immediately after the owned parent's crash.
func TestBBPushCrashChild(t *testing.T) {
	if os.Getenv("EXAMPLE_PUSH_CRASH_CHILD") == "" {
		return
	}
	code := run(context.Background(), []string{os.Getenv("EXAMPLE_PUSH_COMMAND"), "-c", os.Getenv("EXAMPLE_PUSH_CONFIG")}, io.Discard, io.Discard)
	os.Exit(code)
}
func TestBBPushCommandCrashAfterAttemptDoesNotReplay(t *testing.T) {
	for _, command := range []string{"complete", "await-user"} {
		t.Run(command, func(t *testing.T) {
			f := newFixture(t)
			log, _ := setupBBPushCommand(t, f)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBBPushCrashChild$", "-test.timeout=9s")
			child.Env = append(os.Environ(), "EXAMPLE_PUSH_CRASH_CHILD=1", "EXAMPLE_PUSH_COMMAND="+command, "EXAMPLE_PUSH_CONFIG="+f.cfg)
			child.WaitDelay = time.Second
			err := child.Run()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || ctx.Err() != nil {
				t.Fatalf("child did not reach owned crash: %v", err)
			}
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			h, err := report.LoadDeliveries(cfg.Loop.StateDir)
			if err != nil || len(h.Records) != 1 || h.Records[0].Outcome != "attempt_started" {
				t.Fatalf("missing uncertain attempt: %+v %v", h, err)
			}
			if code, _, errs := f.run(command); code != 0 {
				t.Fatal(errs)
			}
			b, _ := os.ReadFile(log)
			if string(b) != "send\n" {
				t.Fatalf("crashed delivery replayed: %q", b)
			}
		})
	}
}
