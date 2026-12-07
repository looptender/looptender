//go:build unix

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/supervise"
)

func TestChildCompletionRequestsOneEarlyCheck(t *testing.T) {
	for _, status := range []string{"completed", "failed", "interrupted"} {
		t.Run(status, func(t *testing.T) {
			f := newFixture(t)
			f.run("enable")
			write(t, filepath.Join(f.bbDir, "thr_primary.children"), `[{"id":"thr_child"}]`, 0600)
			write(t, filepath.Join(f.bbDir, "thr_child.show"), `{"thread":{"id":"thr_child","parentThreadId":"thr_primary","status":"active"}}`, 0600)
			if r := f.tick(); r["action"] != "none" {
				t.Fatalf("%v", r)
			}
			write(t, filepath.Join(f.bbDir, "thr_child.show"), `{"thread":{"id":"thr_child","parentThreadId":"thr_primary","status":"idle"}}`, 0600)
			write(t, filepath.Join(f.bbDir, "thr_primary.log"), fmt.Sprintf(`[{"seq":1,"type":"client/turn/requested","data":{"initiator":"system","systemMessageKind":"child-%s","systemMessageSubject":{"kind":"thread","threadId":"thr_child","outcomes":[{"threadId":"thr_child","status":%q}]}}}]`, status, status), 0600)
			cfg := loadFixture(t, f.cfg)
			poll := func() bool {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				l, err := lock.Acquire(cfg.Loop.StateDir)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Release()
				early := supervise.PollWake(ctx, cfg, nil)
				if ctx.Err() != nil {
					t.Fatalf("notification inspection did not finish: %v", ctx.Err())
				}
				return early
			}
			if !poll() {
				t.Fatal("completion did not request an early check")
			}
			if strings.Contains(f.read("calls"), "thread tell ") {
				t.Fatal("notification poll sent a prompt before the tick")
			}
			if r := f.tick(); r["action"] != "wake" {
				t.Fatalf("%v", r)
			}
			if got := strings.Count(f.read("calls"), "thread tell thr_primary "); got != 1 {
				t.Fatalf("parent prompts=%d", got)
			}
			if poll() {
				t.Fatal("notification replayed")
			}
			if got := strings.Count(f.read("calls"), "thread tell thr_primary "); got != 1 {
				t.Fatalf("duplicate prompt count=%d", got)
			}
			if strings.Contains(f.read("calls"), "thread tell thr_child") {
				t.Fatal("child mutated")
			}
		})
	}
}

func TestDaemonNotificationPollHonorsHoldsAndTickLock(t *testing.T) {
	for _, hold := range []string{"disabled", "pause", "stop", "complete", "await-user", "lock"} {
		t.Run(hold, func(t *testing.T) {
			f := newFixture(t)
			if hold != "disabled" {
				f.run("enable")
			}
			if hold != "disabled" && hold != "lock" {
				f.run(hold)
			}
			cfg := loadFixture(t, f.cfg)
			if hold == "lock" {
				l, err := lock.Acquire(cfg.Loop.StateDir)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Release()
			}
			before := f.read("calls")
			ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			defer cancel()
			if waitForNext(ctx, cfg, controlSignature(cfg.Loop.StateDir), nil) {
				t.Fatal("held loop woke")
			}
			if f.read("calls") != before {
				t.Fatal("held loop queried provider")
			}
		})
	}
}

func TestDaemonSlowNotificationPollIsBounded(t *testing.T) {
	f := newFixture(t)
	f.run("enable")
	write(t, filepath.Join(f.dir, "bin", "bb"), "#!/bin/sh\nexec sleep 5\n", 0755)
	cfg := loadFixture(t, f.cfg)
	start := time.Now()
	if pollWake(context.Background(), cfg) {
		t.Fatal("timed out poll authorized check")
	}
	if time.Since(start) > time.Second {
		t.Fatal("poll blocked control handling")
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
	if _, err := os.Stat(filepath.Join(cfg.Loop.StateDir, "targets", "primary", "bb-cursor.json")); !os.IsNotExist(err) {
		t.Fatal("failed scan wrote cursor")
	}
}
