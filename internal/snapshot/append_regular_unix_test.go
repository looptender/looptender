//go:build unix

package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWritingDoesNotWaitForAPipe(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, write := range map[string]func() error{
		"append": func() error { return AppendLine(pipe, []byte("{}"), 0o600) },
		"write":  func() error { return WriteRegular(pipe, []byte("{}"), 0o600) },
		"open": func() error {
			f, err := OpenRegularFile(pipe, os.O_RDWR, 0)
			if err == nil {
				f.Close()
			}
			return err
		},
	} {
		done := make(chan error, 1)
		go func() { done <- write() }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrNotRegular) {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s waited for a reader", name)
		}
	}
}
