//go:build unix

package config

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAccountSettingsThatAreNotARegularFileAreUnreadable(t *testing.T) {
	dir := accountDirWith(t, "")
	if err := syscall.Mkfifo(filepath.Join(dir, "settings.json"), 0o600); err != nil {
		t.Skip("no FIFO on this system")
	}
	done := make(chan error, 1)
	go func() {
		_, err := ReadAccountSettings(dir)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a FIFO was read as settings")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}
