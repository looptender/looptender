//go:build unix

package lock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func putAtControlLock(t *testing.T, kind, dir string) {
	t.Helper()
	at := filepath.Join(dir, controlFile)
	var err error
	switch kind {
	case "pipe":
		err = syscall.Mkfifo(at, 0o600)
	case "folder":
		err = os.Mkdir(at, 0o700)
	case "link inside":
		if err = os.WriteFile(filepath.Join(dir, "plain"), []byte("kept"), 0o600); err == nil {
			err = os.Symlink("plain", at)
		}
	case "link outside":
		out := filepath.Join(t.TempDir(), "plain")
		if err = os.WriteFile(out, []byte("kept"), 0o600); err == nil {
			err = os.Symlink(out, at)
		}
	case "link to nothing":
		err = os.Symlink(filepath.Join(dir, "absent"), at)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func movedAside(t *testing.T, dir string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, controlFile+controlAsideInfix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestAControlLockThatIsNotAFileIsMovedAside(t *testing.T) {
	for _, kind := range []string{"pipe", "folder", "link inside", "link outside", "link to nothing"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			putAtControlLock(t, kind, dir)
			before, err := os.Lstat(filepath.Join(dir, controlFile))
			if err != nil {
				t.Fatal(err)
			}
			l, err := AcquireNamed(dir, Control)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := AcquireNamed(dir, Control); !errors.Is(err, ErrHeld) {
				t.Errorf("a second holder: %v", err)
			}
			if err := l.Release(); err != nil {
				t.Fatal(err)
			}
			aside := movedAside(t, dir)
			if len(aside) != 1 {
				t.Fatalf("%q", aside)
			}
			if kept, err := os.Lstat(aside[0]); err != nil || !os.SameFile(kept, before) {
				t.Errorf("what was there is not kept: %v", err)
			}
			if info, err := os.Lstat(filepath.Join(dir, controlFile)); err != nil || !info.Mode().IsRegular() {
				t.Errorf("the lock is not a file: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(dir, "absent")); err == nil {
				t.Error("a file was made where the link leads")
			}
		})
	}
}

func TestAControlLockThatCannotBeMovedAsideIsNotUsed(t *testing.T) {
	dir := t.TempDir()
	putAtControlLock(t, "link outside", dir)
	defer FailControlAsideForTest(errors.New("refused for this test"))()
	if _, err := AcquireNamed(dir, Control); !errors.Is(err, ErrControlNotAFile) {
		t.Errorf("%v", err)
	}
	if err := ControlUsable(dir); !errors.Is(err, ErrControlNotAFile) || !strings.Contains(err.Error(), dir) {
		t.Errorf("%v", err)
	}
	if len(movedAside(t, dir)) != 0 {
		t.Error("something was moved")
	}
}

func TestAskingWhetherTheControlLockIsUsableCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := ControlUsable(dir); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("%v", entries)
	}
}

func TestAFolderThatCannotBeWrittenIsReportedAsDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	for _, kind := range []string{"", "pipe"} {
		dir := t.TempDir()
		if kind != "" {
			putAtControlLock(t, kind, dir)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		_, err := AcquireNamed(dir, Control)
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(err, os.ErrPermission) || kind != "" && !errors.Is(err, ErrControlNotAFile) {
			t.Errorf("%q: %v", kind, err)
		}
		var at *os.PathError
		if kind == "" && (!errors.As(err, &at) || at.Op != "open" || at.Path != filepath.Join(dir, controlFile)) {
			t.Errorf("%v", err)
		}
	}
}

func TestOneHolderAtATimeWhileTheControlLockIsReplaced(t *testing.T) {
	dir := t.TempDir()
	var held, both, taken atomic.Int32
	var workers sync.WaitGroup
	var done atomic.Bool
	for range 4 {
		workers.Go(func() {
			for !done.Load() {
				l, err := AcquireNamed(dir, Control)
				if err != nil {
					continue
				}
				if held.Add(1) > 1 {
					both.Add(1)
				}
				taken.Add(1)
				time.Sleep(200 * time.Microsecond)
				held.Add(-1)
				l.Release()
			}
		})
	}
	started := time.Now()
	for replaced := 0; replaced < 20 && time.Since(started) < 30*time.Second; {
		if l, err := AcquireNamed(dir, Control); err == nil {
			if held.Load() != 0 {
				both.Add(1)
			}
			_ = os.Remove(filepath.Join(dir, controlFile))
			_ = os.Symlink("elsewhere", filepath.Join(dir, controlFile))
			l.Release()
			replaced++
		}
		time.Sleep(2 * time.Millisecond)
	}
	done.Store(true)
	workers.Wait()
	if both.Load() != 0 || taken.Load() == 0 || len(movedAside(t, dir)) == 0 {
		t.Errorf("two holders %d times, %d taken, %d moved aside", both.Load(), taken.Load(), len(movedAside(t, dir)))
	}
}
