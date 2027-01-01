//go:build unix

package sessionpipe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func TestObserveRefusesAFIFOWithoutWaiting(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "events.jsonl")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	link := filepath.Join(dir, "link.jsonl")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fifo, link} {
		a := New(config.Sessionpipe{Session: harness + ":" + session, EventsFile: path}, t.TempDir())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		done := make(chan error, 1)
		go func() { _, err := a.Observe(ctx); done <- err }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrNotRegular) {
				t.Errorf("%s: %v, want ErrNotRegular", filepath.Base(path), err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: Observe blocked on a FIFO", filepath.Base(path))
		}
		cancel()
	}
	f, err := openEvents(fifo)
	if err != nil {
		t.Fatalf("a non-blocking open of a FIFO: %v", err)
	}
	f.Close()
}

func TestAFIFOInPlaceOfTheSavedLimitsIsNotWaitedFor(t *testing.T) {
	a := New(config.Sessionpipe{Session: harness + ":" + session, EventsFile: filepath.Join(t.TempDir(), "events.jsonl")}, t.TempDir())
	if err := syscall.Mkfifo(a.limitsStatePath(), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan limitsState, 1)
	go func() { done <- a.loadLimits() }()
	select {
	case s := <-done:
		if s.Offset != 0 || s.Binding != a.binding() {
			t.Errorf("%+v", s)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reading the saved limits blocked on a FIFO")
	}
}

func TestObserveRefusesAFileOthersCanWrite(t *testing.T) {
	f := newFixture(t)
	f.append(line("session.started", 1, t0, nil))
	for _, mode := range []os.FileMode{0o620, 0o602, 0o666} {
		if err := os.Chmod(f.file, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := f.a.Observe(t.Context()); !errors.Is(err, ErrWritableByOthers) {
			t.Errorf("mode %o: %v", mode, err)
		}
	}
	if err := os.Chmod(f.file, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Observe(t.Context()); err != nil {
		t.Fatalf("a file only its owner can write: %v", err)
	}
}

func TestLimitsFileOthersCanReadIsNotRead(t *testing.T) {
	f := newLimitsFixture(t, harness)
	f.both(harness, "session.started", 1, t0, nil, nil)
	f.both(harness, "turn.started", 2, t0.Add(time.Second), nil, nil)
	f.both(harness, "turn.ended", 3, t0.Add(2*time.Second), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"})
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o620, 0o602, 0o660} {
		if err := os.Chmod(f.limits, mode); err != nil {
			t.Fatal(err)
		}
		o := f.observe(t0.Add(3 * time.Second))
		if !errors.Is(limitsRefusal(f.a), ErrLimitsOpenToOthers) || o.ErrorClass != "unknown" {
			t.Errorf("mode %o: the limits file was %v and the class %q, want it refused and the class unknown", mode, limitsRefusal(f.a), o.ErrorClass)
		}
		if _, err := CheckLimitsFile(f.limits); !errors.Is(err, ErrLimitsOpenToOthers) {
			t.Errorf("mode %o: CheckLimitsFile: %v", mode, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.dir, LimitsStateFile)); !os.IsNotExist(err) {
		t.Fatalf("a refused limits file left a record: %v", err)
	}
	if err := os.Chmod(f.limits, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := f.observe(t0.Add(4 * time.Second)); limitsRefusal(f.a) != nil || o.ErrorClass != "rate_limit" {
		t.Fatalf("a private limits file: %v, class %q", limitsRefusal(f.a), o.ErrorClass)
	}
}

func TestLimitsFileInAnOwnerOnlyFolder(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "limits.jsonl")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.jsonl")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		folder, file os.FileMode
		refused      bool
	}{
		{0o700, 0o644, false}, {0o700, 0o640, false}, {0o700, 0o664, true}, {0o700, 0o602, true},
		{0o710, 0o644, true}, {0o701, 0o644, true}, {0o755, 0o644, true}, {0o755, 0o600, false},
	} {
		if err := errors.Join(os.Chmod(folder, tc.folder), os.Chmod(file, tc.file)); err != nil {
			t.Fatal(err)
		}
		for name, path := range map[string]string{"file": file, "link": link} {
			if _, err := CheckLimitsFile(path); errors.Is(err, ErrLimitsOpenToOthers) != tc.refused || !tc.refused && err != nil {
				t.Errorf("%s, folder %o, file %o: %v, want refused %v", name, tc.folder, tc.file, err, tc.refused)
			}
		}
	}
}
