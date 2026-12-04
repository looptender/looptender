package lock

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestFileInfoHeldAndReleased(t *testing.T) {
	for _, l := range []*Lock{nil, {}} {
		if info, err := l.FileInfo(); info != nil || !errors.Is(err, os.ErrClosed) {
			t.Fatalf("absent handle: info=%v err=%v", info, err)
		}
	}
	dir := t.TempDir()
	l, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Release() })
	want, err := os.Stat(filepath.Join(dir, Tick+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.FileInfo()
	if err != nil || got == nil || !os.SameFile(want, got) {
		t.Fatalf("held file identity: info=%v err=%v", got, err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if info, err := l.FileInfo(); info != nil || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("released handle: info=%v err=%v", info, err)
	}
}

func TestFileInfoStatFailure(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "closed")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// A closed descriptor is a private fault fixture, not a legitimate Lock
	// lifecycle. No OS lock was acquired and there is nothing left to release.
	l := &Lock{f: f}
	if info, err := l.FileInfo(); info != nil || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("stat failure: info=%v err=%v", info, err)
	}
}

func TestFileInfoConcurrentRelease(t *testing.T) {
	l, err := Acquire(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Release() })
	want, err := l.FileInfo()
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 16; j++ {
				info, err := l.FileInfo()
				if err == nil {
					if info == nil || !os.SameFile(want, info) {
						t.Errorf("wrong held identity: %v", info)
					}
				} else if info != nil || !errors.Is(err, os.ErrClosed) {
					t.Errorf("unexpected release outcome: info=%v err=%v", info, err)
				}
			}
		}()
	}
	close(start)
	if err := l.Release(); err != nil {
		t.Error(err)
	}
	wg.Wait()
	if info, err := l.FileInfo(); info != nil || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("after all readers: info=%v err=%v", info, err)
	}
}
