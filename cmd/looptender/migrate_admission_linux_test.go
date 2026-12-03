//go:build linux

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/lock/admission"
)

type mismatchedFlock struct{ guard *lock.Lock }

func (g mismatchedFlock) Release() admission.ReleaseResult {
	e := g.guard.Release()
	return admission.ReleaseResult{OwnershipReleased: e == nil, HandleClosed: e == nil, CloseFailed: e != nil}
}

// A nested fixture intentionally substitutes the wrong backend and must FAIL
// the unchanged CLI busy oracle. The outer test verifies that real failure.
func TestMigrateAdmissionGenericFlockControl(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMigrateAdmissionBadFlockFixture$", "-test.count=1")
	cmd.Env = append(os.Environ(), "LOOPTENDER_TEST_BAD_FLOCK=1", "GORACE=atexit_sleep_ms=0")
	b, e := cmd.CombinedOutput()
	if e == nil || !strings.Contains(string(b), "generic flock accepted held admission") {
		t.Fatalf("backend mismatch control ineffective: %v %s", e, b)
	}
}
func TestMigrateAdmissionBadFlockFixture(t *testing.T) {
	if os.Getenv("LOOPTENDER_TEST_BAD_FLOCK") != "1" {
		return
	}
	h := newMigrateHome(t)
	dir, _ := admissionTarget(t, h)
	g, e := admission.TryHoldExisting(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	defer g.Release()
	old := migrateAdmissionProbe
	defer func() { migrateAdmissionProbe = old }()
	migrateAdmissionProbe = func(context.Context, string) (migrateAdmissionGuard, error) {
		l, e := lock.HoldFile(filepath.Join(dir, admission.Name))
		if e != nil {
			return nil, e
		}
		return mismatchedFlock{l}, nil
	}
	code, out, _ := migrateAdmissionRun(t)
	if code != exitFailed || out.Outcome != "refused" {
		t.Fatal("generic flock accepted held admission", code, out.Outcome)
	}
}
