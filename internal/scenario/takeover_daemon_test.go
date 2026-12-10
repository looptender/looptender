//go:build unix

package scenario

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

func TestScenarioIncidentAdoptsInstalledBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a background daemon on the wall clock")
	}
	t.Parallel()
	w := NewWorld(t, time.Now())
	w.AllowSignalExits = true
	w.Init(incidentEvents...)
	w.Fallbacks(fallbacksFile(codexNewThreadFallback), func(l map[string]any) {
		l["group"] = "claude-account-a"
		errs, _ := l["errors"].(map[string]any)
		errs["failover_on"] = []string{"rate_limit"}
		l["probe"] = map[string]any{"cli": w.BinPath("claude")}
		l["daemon"] = map[string]any{"interval": "1h", "control_poll": "200ms"}
	})
	install, launch := adoptionBuilds(t)
	d := startDaemon(t, w, launch)
	stateDir, checked, nudge, adoption, started := d.stateDir, d.checked, d.nudge, d.adoption, d.pid
	checks := &d.checks
	s := checked("daemon: first check", nil)
	w.Check(s, "first wake, owned by the coordinator", all(sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}), ownerIs(w, primaryThread, 1)))

	install("b")
	startLanes(w)
	if err := os.WriteFile(filepath.Join(w.world, "fail.update"), []byte("2"), 0o600); err != nil {
		t.Fatal(err)
	}
	hitLimit(w)
	nudge()
	s = checked("daemon: handoff and adoption", func() bool {
		o, _ := adoption()
		return o != "" && o != "switching"
	})
	o, reason := adoption()
	if o == "refused" && strings.Contains(reason, "a directory of the launch path") {
		if os.Getenv("CI") != "" {
			t.Fatalf("the daemon refused the fixture's directories in CI, so the adoption regression did not run: %s", reason)
		}
		t.Skipf("no directory here passes the daemon's directory checks: %s", reason)
	}
	w.Check(s, "adopted after the handoff", all(
		check(o == "adopted", "adoption %s: %s", o, reason), spawns(w, 1), ownerIs(w, successor, 2),
		targetIs(s, codexCandidate, successor),
	))
	snap, err := daemoninfo.Query(context.Background(), stateDir)
	w.Check(s, "the same process supervises", check(err == nil && snap.ProcessID == started, "daemon %+v %v, started %d", snap, err, started))

	moved := func() bool {
		var moves []Move
		readLines(t, filepath.Join(w.world, "moves.jsonl"), &moves)
		st, err := state.Load(stateDir)
		return len(moves) >= len(lanes) && err == nil && st.ChildMove != nil && st.ChildMove.Done
	}
	for deadline := time.Now().Add(30 * time.Second); !moved(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the new build did not finish the child moves")
		}
		nudge()
	}
	*checks = countTicks(stateDir)
	nudge()
	s = checked("daemon: next check on the new build", nil)
	converged(w, s)

	install("older")
	nudge()
	s = checked("daemon: an older build installed", func() bool { o, _ := adoption(); return o == "refused" })
	o, reason = adoption()
	w.Check(s, "older build refused", all(
		check(o == "refused" && strings.Contains(reason, "older than this loop's state format"), "adoption %s: %s", o, reason),
		nothingSent(s),
	))
	nudge()
	s = checked("daemon: still supervising", nil)
	converged(w, s)
	snap, err = daemoninfo.Query(context.Background(), stateDir)
	w.Check(s, "the daemon carries on", check(err == nil && snap.ProcessID == started, "daemon %+v %v", snap, err))
	oldThreadRefused(w)
}

func goTool(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	p := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(p); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("the Go toolchain is not available in CI to build a second build")
		}
		t.Skip("the Go toolchain is not available to build a second build")
	}
	return p
}

func adoptionBuilds(t *testing.T) (install func(label string), launch string) {
	t.Helper()
	dir := adoptFixtureDir(t)
	install = func(label string) {
		t.Helper()
		tmp := filepath.Join(dir, "current.tmp")
		os.Remove(tmp)
		if err := os.Symlink(filepath.Join("builds", label), tmp); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(dir, "current")); err != nil {
			t.Fatal(err)
		}
	}
	for _, label := range []string{"a", "b"} {
		dst := filepath.Join(dir, "builds", label, "looptender")
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		var err error
		if label == "a" {
			var b []byte
			if b, err = os.ReadFile(keepgoingBin); err == nil {
				err = os.WriteFile(dst, b, 0o700)
			}
		} else {
			cmd := exec.Command(goTool(t), "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X main.version=fixture-installed", "-o", dst, "../../cmd/looptender")
			if b, berr := cmd.CombinedOutput(); berr != nil {
				t.Fatalf("build: %v\n%s", berr, b)
			}
		}
		if err == nil {
			err = testexec.RunOnce(dst, nil, "version")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	older := filepath.Join(dir, "builds", "older", "looptender")
	if err := os.MkdirAll(filepath.Dir(older), 0o700); err != nil {
		t.Fatal(err)
	}
	testexec.Script(t, older, "#!/bin/sh\nif [ \"$1\" = __adopt-build ] && [ \"$2\" = --probe ]; then echo '{\"protocol\":1,\"stateFormat\":1,\"version\":\"fixture-older\"}'; exit 0; fi\nexit 0\n")
	install("a")
	launch = filepath.Join(dir, "bin", "looptender")
	if err := os.MkdirAll(filepath.Dir(launch), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "current", "looptender"), launch); err != nil {
		t.Fatal(err)
	}

	return install, launch
}

type daemonRun struct {
	stateDir string
	pid      int
	checks   int
	checked  func(label string, more func() bool) *Step
	nudge    func()
	adoption func() (outcome, reason string)
}

func startDaemon(t *testing.T, w *World, launch string) *daemonRun {
	t.Helper()
	stateDir := w.runtimeDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := exec.CommandContext(ctx, launch, "start", "--background", "--json", "-c", w.Config)
	start.Dir = w.Root
	start.Env = append(append([]string{}, w.env...), "BB_THREAD_ID="+primaryThread)
	out, err := start.Output()
	var started struct{ PID int }
	if json.Unmarshal(out, &started) == nil && started.PID > 1 {
		pid := started.PID
		t.Cleanup(func() { stopBackgroundDaemon(t, pid, stateDir) })
	}
	if err != nil || started.PID <= 1 {
		t.Fatalf("start: %v %s", err, out)
	}
	d := &daemonRun{stateDir: stateDir, pid: started.PID}
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		for _, f := range []string{filepath.Join(stateDir, state.LogName), filepath.Join(stateDir, "build-adoption.json"), filepath.Join(w.world, "moves.jsonl")} {
			b, err := os.ReadFile(f)
			t.Logf("%s (%v):\n%s", filepath.Base(f), err, b)
		}
	})

	d.checked = func(label string, more func() bool) *Step {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			n := countTicks(stateDir)
			if n > d.checks && (more == nil || more()) {
				d.checks = n
				break
			}
			if time.Now().After(deadline) {
				b, _ := os.ReadFile(filepath.Join(stateDir, state.LogName))
				t.Fatalf("%s: no check recorded (%d so far)\nruns.jsonl:\n%s", label, n, b)
			}
			time.Sleep(50 * time.Millisecond)
		}
		w.At(time.Now().UTC())
		return w.record(label, Result{}, nil)
	}
	d.nudge = func() {
		now := time.Now()
		if err := os.Chtimes(filepath.Join(stateDir, "control.json"), now, now); err != nil {
			t.Fatal(err)
		}
	}
	d.adoption = func() (outcome, reason string) {
		var r struct{ Outcome, Reason string }
		b, err := os.ReadFile(filepath.Join(stateDir, "build-adoption.json"))
		if err == nil {
			json.Unmarshal(b, &r)
		}
		return r.Outcome, r.Reason
	}

	return d
}

func countTicks(stateDir string) int {
	b, err := os.ReadFile(filepath.Join(stateDir, state.LogName))
	if err != nil {
		return 0
	}
	return strings.Count(string(b), `"event":"tick"`)
}

func adoptFixtureDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp(".", ".adopt-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	abs, err := filepath.Abs(d)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func stopBackgroundDaemon(t *testing.T, pid int, stateDir string) {
	t.Helper()
	if pid <= 1 || pid == os.Getpid() || pid == syscall.Getpgrp() {
		return
	}
	reapDirect := func() {
		var ws syscall.WaitStatus
		for {
			_, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
			if err != syscall.EINTR {
				break
			}
		}
	}
	groupAlive := func() bool {
		return syscall.Kill(-pid, 0) == nil
	}
	locksHeld := func() bool {
		if stateDir == "" {
			return false
		}
		for _, name := range []string{lock.Daemon, lock.Tick} {
			if held, err := lock.Held(stateDir, name); err != nil || held {
				return true
			}
		}
		return false
	}
	done := func() bool {
		reapDirect()
		return !groupAlive() && !locksHeld()
	}
	for _, step := range []struct {
		sig  syscall.Signal
		wait time.Duration
	}{
		{syscall.SIGTERM, 2 * time.Second},
		{syscall.SIGKILL, 10 * time.Second},
	} {
		if done() {
			return
		}
		_ = syscall.Kill(-pid, step.sig)
		for deadline := time.Now().Add(step.wait); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if done() {
				return
			}
		}
	}
	if !done() {
		t.Errorf("cleanup: background daemon process group %d or locks did not exit before tempdir removal", pid)
	}
}

func TestStopBackgroundDaemonReapsGroupBeforeTempDir(t *testing.T) {
	stopBackgroundDaemon(t, 1, "")
	stopBackgroundDaemon(t, os.Getpid(), "")
	stopBackgroundDaemon(t, syscall.Getpgrp(), "")

	var leaderPID int
	t.Run("detached-group", func(t *testing.T) {
		root := t.TempDir()
		workDir := filepath.Join(root, "work")
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			t.Fatal(err)
		}
		pidFile := filepath.Join(root, "leader.pid")
		script := filepath.Join(root, "daemon.sh")
		body := "#!/bin/sh\n" +
			"trap '' TERM\n" +
			"(\n" +
			"  trap '' TERM\n" +
			"  i=0\n" +
			"  while :; do\n" +
			"    echo \"$i\" > \"" + filepath.Join(workDir, "tick.tmp") + "\"\n" +
			"    i=$((i + 1))\n" +
			"    sleep 0.05\n" +
			"  done\n" +
			") &\n" +
			"echo $$ > \"" + pidFile + ".tmp\"\n" +
			"mv \"" + pidFile + ".tmp\" \"" + pidFile + "\"\n" +
			"wait\n"
		if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(script)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if b, err := os.ReadFile(pidFile); err == nil {
				if _, serr := os.Stat(filepath.Join(workDir, "tick.tmp")); serr == nil {
					if n, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && n > 1 {
						leaderPID = n
						break
					}
				}
			}
			if time.Now().After(deadline) {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				_ = cmd.Wait()
				t.Fatal("detached script did not start")
			}
		}
		t.Cleanup(func() {
			stopBackgroundDaemon(t, leaderPID, "")
			_ = cmd.Process.Release()
		})
	})
	if leaderPID <= 1 {
		t.Fatal("missing leader PID")
	}
	if err := syscall.Kill(-leaderPID, 0); err != syscall.ESRCH {
		t.Fatalf("process group -%d still alive after TempDir cleanup: %v", leaderPID, err)
	}
}
