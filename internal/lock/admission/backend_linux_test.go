//go:build linux

package admission

import (
	"context"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
)

// Ordinary flock is intentionally NOT a matching probe for the new OFD lock.
// Future migration wiring must use TryHoldExisting, not just add a filename.
func TestAdmissionLinuxMatchingProbeIsNotFlock(t *testing.T) {
	dir := t.TempDir()
	g := held(t, dir)
	f, e := os.OpenFile(filepath.Join(dir, Name), os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		t.Fatalf("unexpected flock/OFD interaction: %v", e)
	}
	defer unix.Flock(int(f.Fd()), unix.LOCK_UN)
	if other, e := TryHoldExisting(context.Background(), dir); other != nil || e != ErrBusy {
		t.Fatal("matching probe lost exclusion", e)
	}
	state(t, dir, Pending)
	g.Release()
}
