//go:build unix

package state

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLoopRoleNeverBlocksOnAFIFO(t *testing.T) {
	dir := realTempDir(t)
	if err := syscall.Mkfifo(filepath.Join(dir, LoopRoleName), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := LoadLoopRole(dir)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrLoopRole) {
			t.Fatalf("a FIFO was read as a record: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading the role blocked on a FIFO")
	}
	if err := SaveLoopRole(dir, LoopRole{Role: RoleTask}, time.Now()); !errors.Is(err, ErrLoopRole) {
		t.Fatalf("a FIFO was replaced: %v", err)
	}
}
