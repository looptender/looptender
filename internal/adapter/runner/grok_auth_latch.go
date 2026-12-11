package runner

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

const grokACPAuthLatchName = "acp-grok-auth-latch"

func (d Dir) GrokAuthLatched() bool {
	_, err := os.Lstat(d.path(grokACPAuthLatchName))
	return !errors.Is(err, os.ErrNotExist)
}

func (d Dir) latchGrokAuth() error {
	return snapshot.WriteFileAtomic(d.path(grokACPAuthLatchName), []byte("authenticate sent\n"), 0o600, true)
}

func (d Dir) releaseGrokAuth() error {
	if err := os.Remove(d.path(grokACPAuthLatchName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func ReleaseGrokAuthLatches(stateDir string) error {
	targets := filepath.Join(stateDir, "targets")
	entries, err := os.ReadDir(targets)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := Dir(filepath.Join(targets, e.Name())).releaseGrokAuth(); err != nil && first == nil {
			first = err
		}
	}
	return first
}
