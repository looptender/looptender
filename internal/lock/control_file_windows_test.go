package lock

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAHeldControlLockIsNeverMovedAsideOnWindows(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, controlFile)
	if err := os.Mkdir(at, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := AcquireNamed(dir, Control)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	before, err := os.Lstat(at)
	if err != nil || !before.Mode().IsRegular() {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := renameControlAside(root, controlFile, "late"); err != nil {
		t.Error(err)
	}
	if now, err := os.Lstat(at); err != nil || !os.SameFile(before, now) {
		t.Errorf("the held lock was moved: %v", err)
	}
	if _, err := AcquireNamed(dir, Control); err == nil {
		t.Error("a second holder")
	}
}

func TestManyHoldersMovingAFolderAsideHoldOneAtATimeOnWindows(t *testing.T) {
	for range 40 {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, controlFile), 0o700); err != nil {
			t.Fatal(err)
		}
		var held, both, taken atomic.Int32
		var workers sync.WaitGroup
		for range 8 {
			workers.Go(func() {
				l, err := AcquireNamed(dir, Control)
				if err != nil {
					return
				}
				if held.Add(1) > 1 {
					both.Add(1)
				}
				taken.Add(1)
				time.Sleep(2 * time.Millisecond)
				held.Add(-1)
				l.Release()
			})
		}
		workers.Wait()
		if both.Load() != 0 || taken.Load() == 0 {
			t.Fatalf("two holders %d times, %d taken", both.Load(), taken.Load())
		}
	}
}
