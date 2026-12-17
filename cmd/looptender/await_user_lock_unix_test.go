//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
)

func TestAwaitUserControlLockDenied(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.dir, "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "control.lock")
	write(t, path, "", 0400)
	if file, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
		file.Close()
		t.Skip("fixture can write read-only files")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	before := []byte(`{"enabled":true,"paused":true}`)
	record := filepath.Join(dir, control.FileName)
	write(t, record, string(before), 0600)
	code, out, errs := f.run("await-user", "--note", "fictional private question")
	if code != exitFailed || out != "" || strings.Contains(errs, dir) || strings.Contains(errs, "fictional private question") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
	for _, want := range []string{"await-user request failed", "permission denied", "control lock", "looptender status", "before assuming a hold or retrying", "Report the failure to the person", "Never grant write access to the state folder"} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing %q", want)
		}
	}
	after, err := os.ReadFile(record)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("control record changed", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || f.hooks.types() != "" {
		t.Fatal("unexpected state or report", entries, err, f.hooks.types())
	}
	if code, _, errs := f.run("disable"); code != exitFailed || !strings.Contains(errs, path) || strings.Contains(errs, "await-user") {
		t.Fatal(code, errs)
	}
}

func TestAwaitUserControlLockBusy(t *testing.T) {
	f := newFixture(t)
	l, err := lock.AcquireNamed(filepath.Join(f.dir, "state"), lock.Control)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if code, _, errs := f.run("await-user"); code != exitSkipped || strings.TrimSpace(errs) != lock.ErrHeld.Error() {
		t.Fatal(code, errs)
	}
}

func TestControlLockOpenDenied(t *testing.T) {
	dir := "example-state"
	path := filepath.Join(dir, "control.lock")
	denied := &os.PathError{Op: "open", Path: path, Err: syscall.EPERM}
	if !controlLockOpenDenied(dir, denied) {
		t.Fatal("operation not permitted was missed")
	}
	for _, err := range []error{
		errors.New(denied.Error()),
		&os.PathError{Op: "open", Path: path, Err: errors.New("permission denied")},
		&os.PathError{Op: "open", Path: filepath.Join(dir, control.FileName), Err: syscall.EACCES},
		&os.PathError{Op: "open", Path: filepath.Join(dir, "tick.lock"), Err: syscall.EACCES},
		&os.PathError{Op: "open", Path: filepath.Join("other", "control.lock"), Err: syscall.EACCES},
		&os.PathError{Op: "write", Path: path, Err: syscall.EACCES},
		control.ErrAssignment,
		errControlHistory,
	} {
		if controlLockOpenDenied(dir, err) {
			t.Errorf("misclassified %v", err)
		}
	}
}
