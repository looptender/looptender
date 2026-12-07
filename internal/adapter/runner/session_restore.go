package runner

import (
	"io"
	"os"

	"github.com/looptender/looptender/internal/snapshot"
)

var writeRestoredSession = func(f *os.File, b []byte) (int, error) { return f.Write(b) }
var closeRestoredSession = func(f *os.File) error { return f.Close() }
var replaceRestoredSession = snapshot.ReplaceAtomic

func (d Dir) restoreCompletedSession(id string) error {
	if id == "" {
		return nil
	}
	f, err := os.CreateTemp(string(d), ".session-restore-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	b := []byte(id + "\n")
	n, writeErr := writeRestoredSession(f, b)
	closeErr := closeRestoredSession(f)
	_ = f.Close()
	if writeErr != nil {
		return writeErr
	}
	if n != len(b) {
		return io.ErrShortWrite
	}
	if closeErr != nil {
		return closeErr
	}
	return replaceRestoredSession(f.Name(), d.path("session"))
}
