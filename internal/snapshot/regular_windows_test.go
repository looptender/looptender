package snapshot

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestANamedPipeIsRefusedOnWindows(t *testing.T) {
	path := fmt.Sprintf(`\\.\pipe\example-looptender-%d`, os.Getpid())
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	for how, read := range map[string]func() error{
		"a configuration": func() error { _, err := ReadRegular(path, 64); return err },
		"a record":        func() error { _, err := ReadRecord(path); return err },
		"an append":       func() error { return AppendLine(path, []byte("{}"), 0o600) },
		"a write":         func() error { return WriteRegular(path, []byte("{}"), 0o600) },
	} {
		pipe, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX, windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT, windows.PIPE_UNLIMITED_INSTANCES, 64, 64, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- read() }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrNotRegular) {
				t.Errorf("%s: %v", how, err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: no answer", how)
		}
		windows.CloseHandle(pipe)
	}
}
