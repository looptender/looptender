//go:build unix

package projectnames

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSpellingStoreNeverBlocksOnAFIFO(t *testing.T) {
	root := realDir(t)
	project := mkdir(t, filepath.Join(root, "example"))
	store := mkdir(t, filepath.Join(root, "store"))
	if err := syscall.Mkfifo(filepath.Join(store, FileName), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := Get(store, project)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("a FIFO was read: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading blocked on a FIFO")
	}
	if err := Set(store, project, "Example", now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a FIFO was replaced: %v", err)
	}
}

func TestTheLockNeverBlocksOnAFIFO(t *testing.T) {
	root := realDir(t)
	project := mkdir(t, filepath.Join(root, "example"))
	store := mkdir(t, filepath.Join(root, "store"))
	if err := syscall.Mkfifo(filepath.Join(store, lockName+".lock"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Set(store, project, "Example", now) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("a FIFO was used as the lock: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("taking the lock blocked on a FIFO")
	}
}
