//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

// serviceStart runs the entry a launchd or systemd service runs, once, as
// its manager would after each exit.
func serviceStart(t *testing.T, f *fixture, stateDir string) (int, string) {
	t.Helper()
	canon, err := canonicalFuturePath(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var errs bytes.Buffer
	code := run(ctx, []string{"__service-daemon", "-c", f.cfg, "--state-dir", canon}, &errs, &errs)
	return code, errs.String()
}

// superseded declares that another loop carries the work. (A loop owned by
// a BB thread does not refuse a service: it runs with no BB_THREAD_ID.)
func superseded(t *testing.T, stateDir string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateDir, control.File{Enabled: true, SupersededBy: "fictional-successor"}); err != nil {
		t.Fatal(err)
	}
}

// A service refused for good (the loop is superseded) exits 0,
// which neither launchd's KeepAlive SuccessfulExit=false nor systemd's
// Restart=on-failure restarts after, and status, doctor and the panel say
// so with what to do. Before this it exited 1 and was restarted every 30s.
func TestServiceRefusedForGoodStopsAndSaysSo(t *testing.T) {
	f := newFixture(t)
	stateDir := filepath.Join(f.dir, "state")
	superseded(t, stateDir)
	before, _ := os.ReadFile(filepath.Join(stateDir, control.FileName))
	code, msg := serviceStart(t, f, stateDir)
	if code != exitOK || !strings.Contains(msg, "does not restart it") {
		t.Fatalf("exit %d: %s", code, msg)
	}
	r := loadStartRefusal(stateDir)
	if r == nil || !r.ServiceStopped || r.Reason != refusedSuperseded || r.Mode != "service" || r.Count != 1 {
		t.Fatalf("%+v", r)
	}
	if after, _ := os.ReadFile(filepath.Join(stateDir, control.FileName)); !bytes.Equal(before, after) {
		t.Fatal("a refused service changed control")
	}
	// A person starting it again into the same refusal: counted on.
	if code, _ := serviceStart(t, f, stateDir); code != exitOK || loadStartRefusal(stateDir).Count != 2 {
		t.Fatalf("second start: %d %+v", code, loadStartRefusal(stateDir))
	}
	_, out, _ := f.run("status")
	if !strings.Contains(out, "supervisor: the service was refused at") || !strings.Contains(out, "(2 times since") ||
		!strings.Contains(out, "the loop is superseded by another") || !strings.Contains(out, "looptender service remove") {
		t.Fatalf("status:\n%s", out)
	}
	if strings.Count(out, "\nsupervisor") != 1 {
		t.Fatalf("not one line:\n%s", out)
	}
	_, r2 := doctorOfFixture(t, f)
	var found bool
	for _, c := range r2.Checks {
		if c.ID == "supervisor.service_stopped" && c.Status == "error" && strings.Contains(c.Fix, "looptender service remove") {
			found = true
		}
	}
	if !found {
		t.Fatalf("doctor: %+v", r2.Checks)
	}
	st := &statusOut{SupervisorStartRefused: currentStartRefusal(stateDir, time.Time{}, daemonStatus{})}
	cb := dockCheckedByOf(&clientSnapshot{Daemon: daemonStatus{State: "not_recorded"}}, st, "service-launchd.json")
	if cb.Kind != "service_stopped" || !strings.Contains(cb.Text, "the loop is superseded by another") {
		t.Fatalf("panel: %+v", cb)
	}
	// A check recorded after it hides it; a supervisor that starts removes it.
	if currentStartRefusal(stateDir, time.Now().Add(time.Minute), daemonStatus{}) != nil {
		t.Fatal("shown after a later check")
	}
	clearStartRefused(stateDir)
	if loadStartRefusal(stateDir) != nil {
		t.Fatal("record kept after a supervisor started")
	}
}

// The control: the same refusal outside a service, and a refusal that may
// clear by itself inside one, still fail, so a manager retries them.
func TestServiceRefusalThatMayClearIsRetried(t *testing.T) {
	f := newFixture(t)
	stateDir := filepath.Join(f.dir, "state")
	superseded(t, stateDir)
	var errs bytes.Buffer
	if code := run(context.Background(), []string{"daemon", "-c", f.cfg}, &errs, &errs); code != exitFailed {
		t.Fatalf("daemon: %d %s", code, &errs)
	}
	if r := loadStartRefusal(stateDir); r == nil || r.ServiceStopped {
		t.Fatalf("daemon: %+v", r)
	}
	// An ownership record that cannot be read is not a lasting refusal.
	os.Remove(filepath.Join(stateDir, startRefusalName))
	if err := os.WriteFile(filepath.Join(stateDir, control.FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, msg := serviceStart(t, f, stateDir); code != exitFailed {
		t.Fatalf("unreadable control: %d %s", code, msg)
	}
	if r := loadStartRefusal(stateDir); r != nil && r.ServiceStopped {
		t.Fatalf("unreadable control stopped the service: %+v", r)
	}
}

// A configuration that now names another state directory stops the
// service, and status for the configured loop says so.
func TestServiceForAnotherStateDirectoryStops(t *testing.T) {
	f := newFixture(t)
	stateDir := filepath.Join(f.dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	code, msg := serviceStart(t, f, filepath.Join(f.dir, "installed-for"))
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, msg)
	}
	if r := loadStartRefusal(stateDir); r == nil || !r.ServiceStopped || r.Reason != refusedStateDirChanged || !strings.Contains(r.serviceFix(), "--state-dir") {
		t.Fatalf("%+v", r)
	}
}

// Only a write denied for good stops a service; a full disk or an I/O
// error is retried.
func TestWriteDeniedForGood(t *testing.T) {
	place := daemonWritePlace{role: "the loop's state", dir: "/example/state"}
	for cause, want := range map[error]bool{
		os.ErrPermission:             true,
		syscall.EACCES:               true,
		syscall.EPERM:                true,
		syscall.EROFS:                true,
		errors.New(errNotADirectory): true,
		syscall.ENOSPC:               false,
		syscall.EIO:                  false,
		errors.New("something else"): false,
	} {
		err := error(&errNotWritable{place: place, dir: place.dir, cause: cause})
		if got := writeDeniedForGood(err); got != want {
			t.Errorf("%v: %v", cause, got)
		}
		dir := t.TempDir()
		var errs bytes.Buffer
		code := unwritableRefused(env{context.Background(), &errs, &errs}, dir, "example-loop", "service", err)
		if r := loadStartRefusal(dir); (code == exitOK) != want || (r != nil) != want || want && (r.Reason != refusedUnwritable || r.Place != place.role) {
			t.Errorf("%v: exit %d, %+v", cause, code, r)
		}
		if code := unwritableRefused(env{context.Background(), &errs, &errs}, t.TempDir(), "example-loop", "daemon", err); code != exitFailed {
			t.Errorf("%v outside a service: %d", cause, code)
		}
	}
	if writeDeniedForGood(errors.New("not wrapped")) {
		t.Error("an error that is not a write probe's")
	}
}
