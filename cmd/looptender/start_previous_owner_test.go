//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/lock"
)

func TestStartBackgroundWaitsForPreviousOwnerDaemon(t *testing.T) {
	savedWait, savedPoll := previousOwnerExitWait, previousOwnerExitPoll
	t.Cleanup(func() { previousOwnerExitWait, previousOwnerExitPoll = savedWait, savedPoll })
	previousOwnerExitPoll = 10 * time.Millisecond

	cases := []struct {
		name        string
		daemonGen   uint64
		caller      string
		dryRun      bool
		wait        time.Duration
		after       string
		asJSON      bool
		wantCode    int
		wantHandled bool
		wantOut     string
		wantErr     string
		wantReason  string
		maxElapsed  time.Duration
	}{
		{name: "previous owner exits during the wait", daemonGen: 3, wait: 5 * time.Second, after: "exit", wantHandled: false, maxElapsed: 4 * time.Second},
		{name: "previous owner closes diagnostics before its lock", daemonGen: 3, wait: 5 * time.Second, after: "close-then-exit", wantHandled: false, maxElapsed: 4 * time.Second},
		{name: "previous owner follows the move", daemonGen: 3, wait: 5 * time.Second, after: "adopt", wantCode: exitOK, wantHandled: true, wantOut: "daemon already running for", maxElapsed: 4 * time.Second},
		{name: "previous owner still exiting at the deadline", daemonGen: 3, wait: 150 * time.Millisecond, wantCode: exitSkipped, wantHandled: true, wantErr: "started for a previous owner (generation 3, now 4) and is exiting because the loop's ownership moved; nothing was started. Retry start in a moment"},
		{name: "previous owner still exiting, json", daemonGen: 3, wait: 150 * time.Millisecond, asJSON: true, wantCode: exitSkipped, wantHandled: true, wantErr: "is exiting because the loop's ownership moved", wantReason: "previous_owner_exiting"},
		{name: "current owner daemon is reported, not waited for", daemonGen: 4, wait: 5 * time.Second, wantCode: exitOK, wantHandled: true, wantOut: "daemon already running for", maxElapsed: time.Second},
		{name: "conflicting caller is refused at once", daemonGen: 3, caller: "thr_conflicting_caller", wait: 5 * time.Second, wantCode: exitSkipped, wantHandled: true, wantErr: "another daemon is running for", maxElapsed: time.Second},
		{name: "dry-run daemon is refused at once", daemonGen: 3, dryRun: true, wait: 5 * time.Second, wantCode: exitSkipped, wantHandled: true, wantErr: "another daemon is running for", maxElapsed: time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			previousOwnerExitWait = tc.wait
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			dir := cfg.Loop.StateDir
			ctl := control.File{Enabled: true, AwaitingUser: true, BBTarget: cfg.Loop.BB.Thread, Ownership: &control.Ownership{ThreadID: cfg.Loop.BB.Thread, Generation: 4}}
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			caller := cfg.Loop.BB.Thread
			if tc.caller != "" {
				caller = tc.caller
			}
			t.Setenv("BB_THREAD_ID", caller)
			daemonLock, err := lock.AcquireNamed(dir, lock.Daemon)
			if err != nil {
				t.Fatal(err)
			}
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { daemonLock.Release() }) }
			monitor, err := daemoninfo.StartWithLease(dir, version, tc.dryRun, daemonLock.DiagnosticLease())
			if err != nil {
				t.Fatal(err)
			}
			monitor.SetOwner(daemoninfo.Owner{Bound: true, Generation: tc.daemonGen})
			done := make(chan struct{})
			go func() {
				defer close(done)
				time.Sleep(80 * time.Millisecond)
				switch tc.after {
				case "exit":
					monitor.Close()
					release()
				case "close-then-exit":
					monitor.Close()
					time.Sleep(100 * time.Millisecond)
					release()
				case "adopt":
					monitor.SetOwner(daemoninfo.Owner{Bound: true, Generation: 4})
				}
			}()
			t.Cleanup(func() {
				<-done
				monitor.Close()
				release()
			})
			before, _ := os.ReadFile(filepath.Join(dir, control.FileName))

			var out, errs bytes.Buffer
			start := time.Now()
			code, handled := reportRunningBackgroundDaemon(env{context.Background(), &out, &errs}, cfg, tc.asJSON)
			elapsed := time.Since(start)

			if code != tc.wantCode || handled != tc.wantHandled {
				t.Fatalf("code=%d handled=%v out=%q err=%q", code, handled, out.String(), errs.String())
			}
			if tc.wantOut != "" && !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("out %q", out.String())
			}
			if tc.wantErr != "" && !strings.Contains(errs.String(), tc.wantErr) {
				t.Fatalf("err %q", errs.String())
			}
			if tc.wantErr == "" && errs.Len() != 0 {
				t.Fatalf("unexpected err %q", errs.String())
			}
			if tc.wantReason != "" {
				var res startJSON
				if json.Unmarshal(out.Bytes(), &res) != nil || res.Outcome != "failed" || res.ExitCode != exitSkipped || res.Reason != tc.wantReason {
					t.Fatalf("json %q", out.String())
				}
			}
			if tc.maxElapsed > 0 && elapsed > tc.maxElapsed {
				t.Fatalf("took %v", elapsed)
			}
			if tc.after == "" && !tc.dryRun && tc.daemonGen < 4 && tc.caller == "" && elapsed < tc.wait {
				t.Fatalf("refused before the wait ended: %v", elapsed)
			}
			if after, _ := os.ReadFile(filepath.Join(dir, control.FileName)); !bytes.Equal(before, after) {
				t.Fatal("start mutated control while a daemon ran")
			}
			if tc.after != "exit" && tc.after != "close-then-exit" {
				if l, err := lock.AcquireNamed(dir, lock.Daemon); err == nil {
					l.Release()
					t.Fatal("start released or replaced the running daemon's lock")
				}
			}
		})
	}
}
