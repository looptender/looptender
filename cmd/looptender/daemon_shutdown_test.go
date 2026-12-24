//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

func TestDaemonShutdownPreservesControls(t *testing.T) {
	for _, hold := range []string{"enabled", "disabled", "paused", "stop", "awaiting", "completed"} {
		t.Run(hold, func(t *testing.T) {
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			ctl := control.File{Enabled: hold != "disabled", Ownership: &control.Ownership{ThreadID: "thr_owner", Generation: 3}}
			ctl.Paused = hold == "paused"
			ctl.Stop = hold == "stop"
			ctl.AwaitingUser = hold == "awaiting"
			ctl.Completed = hold == "completed"
			if err := control.Save(cfg.Loop.StateDir, ctl); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
			t.Setenv("BB_THREAD_ID", "thr_owner")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan int, 1)
			var out, errs safeBuffer
			go func() { done <- daemon(env{ctx: ctx, stdout: &out, stderr: &errs}, cfg, f.cfg, true) }()
			waitFor(t, func() bool {
				s, e := daemoninfo.Query(context.Background(), cfg.Loop.StateDir)
				return e == nil && s.Shutdown && s.Phase == "waiting"
			}, "shutdown endpoint")
			code, _, msg := f.run("daemon-shutdown")
			if code != 0 {
				t.Fatalf("shutdown: %d %s", code, msg)
			}
			select {
			case code := <-done:
				if code != 0 {
					t.Fatal(code, errs.String())
				}
			case <-time.After(time.Second):
				t.Fatal("daemon did not join")
			}
			after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
			if !bytes.Equal(before, after) {
				t.Fatal("controls changed")
			}
		})
	}
}

func TestDaemonShutdownBindingRefusals(t *testing.T) {
	for _, change := range []string{"caller", "owner", "target", "goal", "config", "busy", "retired"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			ctl := control.File{Enabled: true, Paused: true, Ownership: &control.Ownership{ThreadID: "thr_owner", Generation: 1}}
			if err := control.Save(cfg.Loop.StateDir, ctl); err != nil {
				t.Fatal(err)
			}
			lease := leaseOf(ctl)
			binding, err := shutdownBinding(cfg, f.cfg, "thr_owner", lease)
			if err != nil {
				t.Fatal(err)
			}
			s, err := daemoninfo.Start(cfg.Loop.StateDir, "fixture", false)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cleanup := enableDaemonShutdown(s, cfg, f.cfg, lease, cancel)
			defer cleanup()
			snap, err := daemoninfo.Query(context.Background(), cfg.Loop.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			caller := "thr_owner"
			switch change {
			case "caller":
				caller = "thr_other"
			case "owner":
				ctl.Ownership.Generation++
				control.Save(cfg.Loop.StateDir, ctl)
			case "target":
				st := state.File{}
				st.ActiveTarget = "codex-main"
				if err := state.Save(cfg.Loop.StateDir, st); err != nil {
					t.Fatal(err)
				}
			case "goal":
				os.WriteFile(filepath.Join(cfg.Loop.StateDir, control.GoalName), []byte(`{"version":900}`), 0600)
			case "config":
				b, _ := os.ReadFile(f.cfg)
				os.WriteFile(f.cfg, append(b, []byte("\n# changed\n")...), 0600)
			case "busy":
				l, e := lock.Acquire(cfg.Loop.StateDir)
				if e != nil {
					t.Fatal(e)
				}
				defer l.Release()
			case "retired":
				ctl.SupersededBy = "fictional-successor"
				control.Save(cfg.Loop.StateDir, ctl)
			}
			before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
			if daemoninfo.Shutdown(context.Background(), cfg.Loop.StateDir, snap, binding, caller, nil) == nil {
				t.Fatal("accepted", change)
			}
			if ctx.Err() != nil {
				t.Fatal("refusal cancelled daemon")
			}
			after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
			if !bytes.Equal(before, after) {
				t.Fatal("refusal changed controls")
			}
		})
	}
}

func TestDaemonShutdownRetainsCheckLockUntilJoin(t *testing.T) {
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctl := control.File{Paused: true}
	if err := control.Save(cfg.Loop.StateDir, ctl); err != nil {
		t.Fatal(err)
	}
	binding, err := shutdownBinding(cfg, f.cfg, "", leaseOf(ctl))
	if err != nil {
		t.Fatal(err)
	}
	s, err := daemoninfo.Start(cfg.Loop.StateDir, "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cleanup := enableDaemonShutdown(s, cfg, f.cfg, leaseOf(ctl), cancel)
	defer cleanup()
	snap, err := daemoninfo.Query(context.Background(), cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := daemoninfo.Shutdown(context.Background(), cfg.Loop.StateDir, snap, binding, "", nil); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("not cancelled")
	}
	if busy, err := lock.Held(cfg.Loop.StateDir, lock.Tick); err != nil || !busy {
		t.Fatal("acceptance released check lock", busy, err)
	}
	if err := daemoninfo.Shutdown(context.Background(), cfg.Loop.StateDir, snap, binding, "", nil); err == nil {
		t.Fatal("replayed request accepted")
	}
	cleanup()
	if busy, err := lock.Held(cfg.Loop.StateDir, lock.Tick); err != nil || busy {
		t.Fatal("join retained check lock", busy, err)
	}
}

func TestDaemonShutdownUnverifiedExitIsBounded(t *testing.T) {
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.Save(cfg.Loop.StateDir, control.File{Paused: true}); err != nil {
		t.Fatal(err)
	}
	s, err := daemoninfo.Start(cfg.Loop.StateDir, "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.EnableShutdown(func(daemoninfo.ShutdownRequest) error { return nil })
	started := time.Now()
	code, _, msg := f.run("daemon-shutdown")
	if code == 0 || !strings.Contains(msg, "exit unverified") || time.Since(started) > 7*time.Second {
		t.Fatalf("unbounded or falsely completed shutdown: %d %s", code, msg)
	}
}

type shutdownDaemon struct {
	t      *testing.T
	f      *fixture
	cfg    *config.Config
	done   chan int
	errs   *safeBuffer
	cancel context.CancelFunc
}

func startShutdownDaemon(t *testing.T, f *fixture) *shutdownDaemon {
	t.Helper()
	f.edit("interval: 30s", "interval: 1h")
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctl := control.File{Enabled: true, Paused: true, Note: "fictional hold", Ownership: &control.Ownership{ThreadID: "thr_owner", Generation: 3}}
	if err := control.Save(cfg.Loop.StateDir, ctl); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "thr_owner")
	ctx, cancel := context.WithCancel(context.Background())
	d := &shutdownDaemon{t: t, f: f, cfg: cfg, done: make(chan int, 1), errs: &safeBuffer{}, cancel: cancel}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		d.done <- daemon(env{ctx: ctx, stdout: &safeBuffer{}, stderr: d.errs}, cfg, f.cfg, true)
	}()
	t.Cleanup(func() { cancel(); <-exited })
	waitFor(t, func() bool { return !d.lastPass().IsZero() }, "first check")
	return d
}

func (f *fixture) edit(from, to string) {
	f.t.Helper()
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	if !strings.Contains(string(b), from) {
		f.t.Fatalf("configuration lacks %q", from)
	}
	write(f.t, f.cfg, strings.Replace(string(b), from, to, 1), 0o600)
}

func (f *fixture) append(path, text string) {
	f.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	write(f.t, path, string(b)+text, 0o600)
}

func (d *shutdownDaemon) lastPass() time.Time {
	s, err := daemoninfo.Query(context.Background(), d.cfg.Loop.StateDir)
	if err != nil || s.Phase != "waiting" || s.LastPassStartedAt == nil {
		return time.Time{}
	}
	return *s.LastPassStartedAt
}

func (d *shutdownDaemon) stops(args ...string) string {
	d.t.Helper()
	before, _ := os.ReadFile(filepath.Join(d.cfg.Loop.StateDir, control.FileName))
	code, _, msg := d.f.run(append([]string{"daemon-shutdown"}, args...)...)
	if code != exitOK {
		d.t.Fatalf("shutdown: %d %s", code, msg)
	}
	select {
	case code := <-d.done:
		if code != exitOK {
			d.t.Fatal(code, d.errs.String())
		}
	case <-time.After(5 * time.Second):
		d.t.Fatal("daemon did not exit")
	}
	after, _ := os.ReadFile(filepath.Join(d.cfg.Loop.StateDir, control.FileName))
	if !bytes.Equal(before, after) {
		d.t.Fatal("controls changed")
	}
	return msg
}

func TestDaemonShutdownAfterAConfigurationEdit(t *testing.T) {
	edits := map[string]func(f *fixture){
		"comment":           func(f *fixture) { f.append(f.cfg, "\n# edited\n") },
		"fallbacks file":    func(f *fixture) { f.append(filepath.Join(f.dir, "fallbacks.yaml"), "\n# edited\n") },
		"invalid fallbacks": func(f *fixture) { write(f.t, filepath.Join(f.dir, "fallbacks.yaml"), "candidates: [", 0o600) },
		"invalid":           func(f *fixture) { f.append(f.cfg, "\nloop: [\n") },
		"refused key":       func(f *fixture) { f.append(f.cfg, "  fictional_key: true\n") },
		"missing": func(f *fixture) {
			if err := os.Remove(f.cfg); err != nil {
				f.t.Fatal(err)
			}
		},
		"another state directory": func(f *fixture) { f.edit("state_dir: state", "state_dir: other") },
	}
	for name, edit := range edits {
		for _, reloaded := range []bool{true, false} {
			t.Run(name+"/"+map[bool]string{true: "reloaded", false: "not reloaded"}[reloaded], func(t *testing.T) {
				f := newFixture(t)
				d := startShutdownDaemon(t, f)
				if code, _, msg := f.run("registry", "add"); code != exitOK {
					t.Fatal(msg)
				}
				edit(f)
				if reloaded {
					edited := time.Now()
					if err := os.Chtimes(filepath.Join(d.cfg.Loop.StateDir, control.FileName), edited, edited); err != nil {
						t.Fatal(err)
					}
					waitFor(t, func() bool { return d.lastPass().After(edited) }, "a check after the edit")
				}
				msg := d.stops()
				_, loadErr := config.Load(f.cfg)
				if warned := strings.Contains(msg, "until it is repaired"); warned != (loadErr != nil) {
					t.Fatalf("warned %t: %s", warned, msg)
				}
			})
		}
	}
}

func TestDaemonShutdownNeedsAStateDirectoryForABrokenUnregisteredConfiguration(t *testing.T) {
	f := newFixture(t)
	d := startShutdownDaemon(t, f)
	f.append(f.cfg, "\nloop: [\n")
	code, _, msg := f.run("daemon-shutdown")
	if code != exitFailed || !strings.Contains(msg, "--state-dir") || strings.Contains(msg, f.dir) {
		t.Fatal(code, msg)
	}
	d.stops("--state-dir", d.cfg.Loop.StateDir)
}

func TestDaemonShutdownAcrossBuilds(t *testing.T) {
	t.Run("command of a newly installed build", func(t *testing.T) {
		f := newFixture(t)
		previous := version
		version = "fictional-old-build"
		d := startShutdownDaemon(t, f)
		version = "fictional-new-build"
		t.Cleanup(func() { version = previous })
		f.append(f.cfg, "\n# edited\n")
		d.stops()
	})
	for _, edited := range []bool{false, true} {
		t.Run(map[bool]string{true: "earlier command after an edit", false: "earlier command"}[edited], func(t *testing.T) {
			f := newFixture(t)
			d := startShutdownDaemon(t, f)
			if edited {
				f.append(f.cfg, "\n# edited\n")
			}
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			binding, err := shutdownBinding(cfg, f.cfg, "thr_owner", nil)
			if err != nil {
				t.Fatal(err)
			}
			snap, err := daemoninfo.Query(context.Background(), cfg.Loop.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			if err := daemoninfo.Shutdown(context.Background(), cfg.Loop.StateDir, snap, binding, "thr_owner", nil); err != nil {
				t.Fatal(err)
			}
			select {
			case <-d.done:
			case <-time.After(5 * time.Second):
				t.Fatal("daemon did not exit")
			}
		})
	}
}

func TestDaemonShutdownNamesTheReason(t *testing.T) {
	for _, reason := range []daemoninfo.ShutdownReason{daemoninfo.ShutdownBusy, daemoninfo.ShutdownConfigurationChanged, daemoninfo.ShutdownOtherConfiguration, daemoninfo.ShutdownControlsChanged, daemoninfo.ShutdownOwnerChanged, daemoninfo.ShutdownTransfer, daemoninfo.ShutdownRecordsUnreadable} {
		t.Run(string(reason), func(t *testing.T) {
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			dir := cfg.Loop.StateDir
			ctl := control.File{Enabled: true, Paused: true, Ownership: &control.Ownership{ThreadID: "thr_owner", Generation: 1}}
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			t.Setenv("BB_THREAD_ID", "thr_owner")
			s, err := daemoninfo.Start(dir, "fixture", false)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			defer enableDaemonShutdown(s, cfg, f.cfg, leaseOf(ctl), cancel)()
			snap, err := daemoninfo.Query(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			proof := shutdownConfigProof(f.cfg)
			if proof.Controls, _, err = shutdownControls(dir, "thr_owner"); err != nil {
				t.Fatal(err)
			}
			switch reason {
			case daemoninfo.ShutdownBusy:
				held, err := lock.Acquire(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
				if code, _, msg := f.run("daemon-shutdown"); code != exitSkipped || !strings.Contains(msg, "(busy)") {
					t.Fatal(code, msg)
				}
			case daemoninfo.ShutdownConfigurationChanged:
				f.append(f.cfg, "\n# edited during the request\n")
			case daemoninfo.ShutdownOtherConfiguration:
				proof.ConfigPath = shutdownConfigProof(filepath.Join(f.dir, "fallbacks.yaml")).ConfigPath
			case daemoninfo.ShutdownControlsChanged:
				ctl.Note = "fictional other hold"
			case daemoninfo.ShutdownOwnerChanged:
				ctl.Ownership.Generation++
			case daemoninfo.ShutdownTransfer:
				ctl.SupersededBy = "fictional-successor"
			case daemoninfo.ShutdownRecordsUnreadable:
				write(t, filepath.Join(dir, control.GoalName), "{", 0o600)
			}
			if err := control.Save(dir, ctl); err != nil {
				t.Fatal(err)
			}
			err = daemoninfo.Shutdown(context.Background(), dir, snap, "", "thr_owner", &proof)
			var refusal *daemoninfo.ShutdownRefusal
			if !errors.As(err, &refusal) || refusal.Reason != reason || strings.Contains(err.Error(), f.dir) {
				t.Fatalf("want %s, got %v", reason, err)
			}
			if ctx.Err() != nil {
				t.Fatal("a refusal ended the supervisor")
			}
		})
	}
}

func TestDaemonShutdownRefusesAnotherLoopsSupervisor(t *testing.T) {
	f := newFixture(t)
	d := startShutdownDaemon(t, f)
	other := filepath.Join(f.dir, "other.yaml")
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, other, string(b), 0o600)
	var out, errs safeBuffer
	code := run(context.Background(), []string{"daemon-shutdown", "-c", other}, &out, &errs)
	if code != exitFailed || !strings.Contains(errs.String(), "(other_configuration)") {
		t.Fatal(code, errs.String())
	}
	d.stops()
}
