//go:build unix

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startTestDaemon runs a daemon for the fixture with the BB_THREAD_ID in
// force now, and waits until it answers and is between checks.
func startTestDaemon(t *testing.T, f *fixture) chan int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"daemon", "-c", f.cfg}, io.Discard, io.Discard) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
	cfg := loadFixture(t, f.cfg)
	deadline := time.Now().Add(3 * time.Second)
	for inspectDaemon(context.Background(), cfg.Loop.StateDir, version, false).Phase != "waiting" {
		if time.Now().After(deadline) {
			t.Fatal("daemon did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return done
}

// A daemon a person started from a terminal (no BB_THREAD_ID) on a loop no
// thread owned keeps supervising when a thread then records ownership with
// enable. It was stopping within one control poll, silently.
func TestPersonStartedDaemonFollowsTheFirstOwnershipClaim(t *testing.T) {
	f := newFixture(t)
	f.run("enable")
	f.run("complete") // nothing is sent while the test runs
	done := startTestDaemon(t, f)
	t.Setenv("BB_THREAD_ID", "thr_owner")
	code, out, errs := f.run("enable")
	if code != 0 {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	if o := ownerControl(t, f).Ownership; o == nil || o.ThreadID != "thr_owner" || o.Generation != 1 {
		t.Fatalf("ownership not recorded: %+v", o)
	}
	select {
	case code := <-done:
		t.Fatalf("daemon stopped after the first ownership claim: exit %d", code)
	case <-time.After(1500 * time.Millisecond):
	}
	if !strings.Contains(out+errs, "keeps supervising") {
		t.Fatalf("enable did not say the running supervisor continues: %q %q", out, errs)
	}
	cfg := loadFixture(t, f.cfg)
	if d := inspectDaemon(context.Background(), cfg.Loop.StateDir, version, false); d.State != "responsive" {
		t.Fatalf("daemon state %s", d.State)
	}
	// A later explicit takeover by another thread still ends it, and says so.
	t.Setenv("BB_THREAD_ID", "thr_new_owner")
	code, out, errs = f.run("enable", "--take-over")
	if code != 0 {
		t.Fatalf("take-over: %d %s", code, errs)
	}
	if !strings.Contains(errs, "will stop") || !strings.Contains(errs, "looptender start --background") {
		t.Fatalf("take-over did not warn that the supervisor stops: %q", errs)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("daemon survived an explicit takeover")
	}
	assertSupervisorStopShown(t, f)
}

// A daemon started from one BB thread on an unowned loop is a competing
// owner when another thread claims the loop: it stops, and enable, the run
// record, status and the panel all say so.
func TestThreadStartedDaemonStopsLoudlyOnAnotherThreadsClaim(t *testing.T) {
	f := newFixture(t)
	f.run("enable")
	f.run("complete")
	t.Setenv("BB_THREAD_ID", "thr_starter")
	// The daemon binds to the unowned loop; it records no ownership itself.
	done := startTestDaemon(t, f)
	if o := ownerControl(t, f).Ownership; o != nil {
		t.Fatalf("daemon start recorded ownership: %+v", o)
	}
	t.Setenv("BB_THREAD_ID", "thr_owner")
	code, out, errs := f.run("enable")
	if code != 0 {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	if !strings.Contains(errs, "will stop") || !strings.Contains(errs, "looptender start --background") {
		t.Fatalf("enable did not warn that the supervisor stops: %q", errs)
	}
	select {
	case code := <-done:
		if code != exitFailed {
			t.Fatalf("daemon exit %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon of another thread kept running")
	}
	assertSupervisorStopShown(t, f)
	// Starting a supervisor from the owner clears it.
	t.Setenv("BB_THREAD_ID", "thr_owner")
	startTestDaemon(t, f)
	code, out, _ = f.run("status")
	if code != 0 || strings.Contains(out, "ownership moved") {
		t.Fatalf("stop still shown after a supervisor started: %s", out)
	}
}

func assertSupervisorStopShown(t *testing.T, f *fixture) {
	t.Helper()
	dir := filepath.Join(f.dir, "state")
	runs, err := os.ReadFile(filepath.Join(dir, "runs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(runs), "\n") {
		if strings.Contains(line, `"event":"daemon"`) && strings.Contains(line, `"reason":"stopped"`) && strings.Contains(line, `"cause":"ownership_changed"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no stop with its cause in runs.jsonl: %s", runs)
	}
	code, out, errs := f.run("status")
	if code != 0 || !strings.Contains(out, "ownership moved") || !strings.Contains(out, "looptender start --background") {
		t.Fatalf("status does not say the supervisor stopped: %d %s %s", code, out, errs)
	}
	// The panel's list (and so the menu) carries a supervisor notice.
	var pout, perr bytes.Buffer
	code = run(context.Background(), []string{"panel", "list", "--json", "--directory", filepath.Join(f.dir, "registry")}, &pout, &perr)
	out, errs = pout.String(), perr.String()
	if code != 0 || !strings.Contains(out, `"supervisor_gone"`) || !strings.Contains(out, "owner changed") {
		t.Fatalf("panel has no notice: %d %s %s", code, out, errs)
	}
}
