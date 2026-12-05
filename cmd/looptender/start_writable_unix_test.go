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

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only directory")
	}
}

// lockDir makes dir (created if missing) readable but not writable, as a
// sandbox that allows reads but not writes there would, until the test ends.
func lockDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
}

func noProbeLeft(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dir, ".looptender-write-probe-*"))
		if len(matches) > 0 {
			t.Fatalf("probe files left behind: %v", matches)
		}
	}
}

func TestProbeWritable(t *testing.T) {
	skipIfRoot(t)
	dir := t.TempDir()
	if got, err := probeWritable(dir); err != nil || got != dir {
		t.Fatalf("writable directory: %q %v", got, err)
	}
	missing := filepath.Join(dir, "not-yet", "made")
	if got, err := probeWritable(missing); err != nil || got != dir {
		t.Fatalf("missing directory under a writable one: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "not-yet")); !os.IsNotExist(err) {
		t.Fatalf("the probe created a directory: %v", err)
	}
	locked := filepath.Join(dir, "locked")
	lockDir(t, locked)
	if got, err := probeWritable(locked); err == nil || got != locked {
		t.Fatalf("read-only directory: %q %v", got, err)
	}
	if got, err := probeWritable(filepath.Join(locked, "registry")); err == nil || got != locked {
		t.Fatalf("missing directory under a read-only one: %q %v", got, err)
	}
	noProbeLeft(t, dir)
}

// Start in both modes, and the daemon itself, refuse before writing anything
// when a directory the daemon must write later cannot be written, and name
// it. The control: with every directory writable, start runs the daemon.
func TestStartRefusesWhereTheDaemonCannotWrite(t *testing.T) {
	skipIfRoot(t)
	for _, place := range []string{"state", "sessions", "registry", "registry parent"} {
		for _, mode := range []string{"--foreground", "--background", "daemon"} {
			t.Run(place+" "+mode, func(t *testing.T) {
				f := newFixture(t)
				stateDir := filepath.Join(f.dir, "state")
				named := map[string]string{
					"state":    stateDir,
					"sessions": filepath.Join(f.dir, "sessions"),
					"registry": filepath.Join(f.dir, "registry"),
				}[place]
				if place == "registry parent" {
					parent := filepath.Join(f.dir, "locked")
					named = filepath.Join(parent, "registry")
					t.Setenv(registryDirEnv, named)
					lockDir(t, parent)
				} else {
					lockDir(t, named)
				}
				// Bounded, so a missing guard fails here rather than running a
				// daemon until the test binary times out.
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				var errs bytes.Buffer
				var code int
				started := false
				switch mode {
				case "daemon":
					code = run(ctx, []string{"daemon", "-c", f.cfg}, io.Discard, &errs)
				case "--background":
					code = startCommand(env{ctx, io.Discard, &errs}, []string{mode, "-c", f.cfg}, nil)
				default:
					code = startCommand(env{ctx, io.Discard, &errs}, []string{mode, "-c", f.cfg}, func(control.File, bool) error {
						started = true
						cancel()
						return nil
					})
				}
				if started {
					t.Fatal("the daemon started")
				}
				msg := errs.String()
				if code != exitFailed || !strings.Contains(msg, named) || !strings.Contains(msg, "cannot be written") ||
					!strings.Contains(msg, "sandboxed agent shell") || !strings.Contains(msg, "looptender service install") {
					t.Fatalf("exit %d, message:\n%s", code, msg)
				}
				if place == "registry parent" && !strings.Contains(msg, "its parent") {
					t.Fatalf("the missing directory's parent is not named:\n%s", msg)
				}
				if ctl, err := control.Load(stateDir); err != nil || ctl.Enabled || ctl.Ownership != nil {
					t.Fatalf("control changed: %+v %v", ctl, err)
				}
			})
		}
	}
	t.Run("control: all writable", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var errs bytes.Buffer
		ready := false
		code := startCommand(env{ctx, io.Discard, &errs}, []string{"--foreground", "-c", f.cfg}, func(got control.File, _ bool) error {
			ready = got.Enabled
			cancel()
			return nil
		})
		if code != exitOK || !ready {
			t.Fatalf("start: %d ready=%v %s", code, ready, &errs)
		}
		noProbeLeft(t, filepath.Join(f.dir, "state"), filepath.Join(f.dir, "sessions"), filepath.Join(f.dir, "registry"), f.dir)
	})
}

// Doctor names a running daemon whose checks fail on the session claim as an
// error of its own, and says it most likely runs in a sandbox when doctor can
// write the claim directory itself.
func TestDoctorReportsADaemonThatCannotTakeSessionClaims(t *testing.T) {
	skipIfRoot(t)
	dir := filepath.Join(t.TempDir(), "sessions")
	t.Setenv(session.DirEnv, dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	failed := state.File{FailedChecks: 69, LastCheck: &state.Check{Outcome: "failed", Reason: supervise.ReasonClaimUnsafe}}
	responsive := daemonStatus{State: "responsive"}
	line := func(st state.File, d daemonStatus) *doctorCheck {
		var r doctorReport
		doctorDaemonClaims(&r, st, true, d)
		for i := range r.Checks {
			if r.Checks[i].ID == "supervisor.session_claims" {
				return &r.Checks[i]
			}
		}
		return nil
	}
	c := line(failed, responsive)
	if c == nil || c.Status != "error" || !strings.Contains(c.Message, "69 checks") || !strings.Contains(c.Message, dir) ||
		!strings.Contains(c.Message, "sandbox") || !strings.Contains(c.Fix, "looptender service install") {
		t.Fatalf("sandboxed daemon: %+v", c)
	}
	lockDir(t, dir)
	if c := line(failed, responsive); c == nil || c.Status != "error" || !strings.Contains(c.Message, "cannot be written by this command either") {
		t.Fatalf("unwritable for doctor too: %+v", c)
	}
	// Controls: no daemon answering, another failure, a completed check.
	if c := line(failed, daemonStatus{State: "unavailable"}); c != nil {
		t.Fatalf("no daemon: %+v", c)
	}
	other := state.File{FailedChecks: 2, LastCheck: &state.Check{Outcome: "failed", Reason: "provider unavailable"}}
	if c := line(other, responsive); c != nil {
		t.Fatalf("another failure: %+v", c)
	}
	ok := state.File{LastCheck: &state.Check{Outcome: "succeeded", Reason: "working"}}
	if c := line(ok, responsive); c != nil {
		t.Fatalf("completed check: %+v", c)
	}
}
