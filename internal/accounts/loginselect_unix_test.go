//go:build unix

package accounts

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSettingsReadRefusesAFIFOWithoutOpeningIt(t *testing.T) {
	ClaudeManagedSettings = func() []string { return nil }
	t.Cleanup(func() { ClaudeManagedSettings = claudeManagedSettings })
	dir := t.TempDir()
	fifo := filepath.Join(dir, "settings.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}
	done := make(chan string, 1)
	go func() { done <- ClaudeSettingsSelector([]string{fifo}) }()
	select {
	case got := <-done:
		if got == "" {
			t.Fatal("a FIFO read as no login setting")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}
