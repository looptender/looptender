package admission

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const modeEnv = "ADMISSION_FIXTURE_MODE"
const dirEnv = "ADMISSION_FIXTURE_DIR"

func fixtureEnv(mode, dir string) []string {
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, modeEnv+"=") && !strings.HasPrefix(v, dirEnv+"=") {
			env = append(env, v)
		}
	}
	return append(env, modeEnv+"="+mode, dirEnv+"="+dir, "GORACE=atexit_sleep_ms=0")
}
func mark(dir, name string) {
	if e := os.WriteFile(filepath.Join(dir, name), nil, 0600); e != nil {
		panic(e)
	}
}
func waitFile(dir, name string, limit time.Duration) error {
	until := time.Now().Add(limit)
	for time.Now().Before(until) {
		if _, e := os.Stat(filepath.Join(dir, name)); e == nil {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return fmt.Errorf("fixture rendezvous timed out")
}
func TestMain(m *testing.M) {
	mode := os.Getenv(modeEnv)
	dir := os.Getenv(dirEnv)
	if mode != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		defer cancel()
		switch mode {
		case "query":
			s, e := Query(ctx, dir)
			if e != nil {
				fmt.Println(e)
				os.Exit(2)
			}
			fmt.Println(s)
			os.Exit(0)
		case "try":
			g, e := TryHoldExisting(ctx, dir)
			if e != nil {
				fmt.Println(e)
				os.Exit(2)
			}
			r := g.Release()
			if r.Err() != nil {
				os.Exit(2)
			}
			os.Exit(0)
		case "survivor":
			mark(dir, "child-ready")
			_ = waitFile(dir, "child-release", 4*time.Second)
			mark(dir, "child-done")
			os.Exit(0)
		case "reader":
			io := defaults()
			original := io.close
			io.close = func(f *os.File) error {
				mark(dir, "reader-ready")
				if waitFile(dir, "release", 5*time.Second) != nil {
					return original(f)
				}
				return original(f)
			}
			s, e := query(ctx, dir, io)
			if e != nil || s != Free {
				os.Exit(2)
			}
			os.Exit(0)
		case "owner", "initializing", "owner-child":
			var g *Guard
			var e error
			if mode == "initializing" {
				io := defaults()
				g, e = acquire(ctx, dir, false, io)
			} else {
				g, e = Acquire(ctx, dir)
			}
			if e != nil || g == nil {
				fmt.Println(e)
				os.Exit(2)
			}
			if mode == "owner-child" {
				cmd := exec.Command(os.Args[0])
				cmd.Env = fixtureEnv("survivor", dir)
				if cmd.Start() != nil {
					os.Exit(2)
				}
				_ = cmd.Process.Release()
				if waitFile(dir, "child-ready", 5*time.Second) != nil {
					os.Exit(2)
				}
			}
			mark(dir, "ready")
			if waitFile(dir, "release", 5*time.Second) != nil {
				os.Exit(2)
			}
			// Deliberate owner exit without Release: no deferred cleanup can supply
			// the OS owner-death evidence this fixture is testing.
			runtime.KeepAlive(g)
			os.Exit(0)
		}
		os.Exit(2)
	}
	os.Exit(m.Run())
}
func child(t *testing.T, mode, dir string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = fixtureEnv(mode, dir)
	if e := cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		mark(dir, "release")
		mark(dir, "child-release")
		select {
		case e := <-done:
			if e != nil {
				t.Error("fixture exited", e)
			}
		case <-time.After(10 * time.Second):
			t.Error("fixture failed to exit")
		}
		cancel()
		if _, e := os.Stat(filepath.Join(dir, "child-ready")); e == nil {
			if e := waitFile(dir, "child-done", 5*time.Second); e != nil {
				t.Error(e)
			}
		}
	})
	return cmd
}
func runChild(t *testing.T, mode, dir string, success bool) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = fixtureEnv(mode, dir)
	b, e := cmd.CombinedOutput()
	if (e == nil) != success {
		t.Fatalf("child %s: %s %v", mode, b, e)
	}
	return strings.TrimSpace(string(b))
}
func TestAdmissionSeparateProcessesAndReaderIsolation(t *testing.T) {
	requireSupported(t)
	dir := t.TempDir()
	g := held(t, dir)
	g.Release()
	if got := runChild(t, "query", dir, true); got != fmt.Sprint(Free) {
		t.Fatal(got)
	}
	child(t, "reader", dir)
	if e := waitFile(dir, "reader-ready", 5*time.Second); e != nil {
		t.Fatal(e)
	}
	owner := held(t, dir)
	state(t, dir, Pending)
	if got := runChild(t, "query", dir, true); got != fmt.Sprint(Pending) {
		t.Fatal(got)
	}
	if got := runChild(t, "try", dir, false); !strings.Contains(got, ErrBusy.Error()) {
		t.Fatal(got)
	}
	owner.Release()
	if got := runChild(t, "query", dir, true); got != fmt.Sprint(Free) {
		t.Fatal(got)
	}
	runChild(t, "try", dir, true)
}
func TestAdmissionOwnerExitAndInterruptedInitialization(t *testing.T) {
	requireSupported(t)
	for _, mode := range []string{"owner", "owner-child", "initializing"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			if mode == "initializing" {
				if e := os.WriteFile(filepath.Join(dir, Name), nil, 0600); e != nil {
					t.Fatal(e)
				}
			}
			cmd := child(t, mode, dir)
			if e := waitFile(dir, "ready", 5*time.Second); e != nil {
				t.Fatal(e)
			}
			if mode == "initializing" {
				if s, e := Query(context.Background(), dir); s != Unknown || e != ErrIncomplete {
					t.Fatalf("partial %v %v", s, e)
				}
			} else {
				state(t, dir, Pending)
			}
			if _, e := Acquire(context.Background(), dir); e != ErrBusy {
				t.Fatalf("owner not exclusive: %v", e)
			}
			mark(dir, "release")
			// Wait for actual OS exit via a separate observer; cmd.Wait is owned by
			// child cleanup's goroutine. The OS query, not PID or age, proves free.
			until := time.Now().Add(5 * time.Second)
			for {
				g, e := TryHoldExisting(context.Background(), dir)
				if e == nil {
					g.Release()
					break
				}
				if time.Now().After(until) {
					t.Fatal("owner exclusion did not release")
				}
				time.Sleep(5 * time.Millisecond)
			}
			_ = cmd // exact owned process is joined by cleanup; no PID reopening/signals
			if mode == "owner-child" {
				if _, e := os.Stat(filepath.Join(dir, "child-ready")); e != nil {
					t.Fatal(e)
				}
				if _, e := os.Stat(filepath.Join(dir, "child-done")); !os.IsNotExist(e) {
					t.Fatal("child did not outlive owner")
				}
			}
			next := held(t, dir)
			next.Release()
			state(t, dir, Free)
			b, e := os.ReadFile(filepath.Join(dir, Name))
			if e != nil || string(b) != "1" {
				t.Fatalf("recovered sentinel %q %v", b, e)
			}
		})
	}
}
