//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/control"
)

// createDecisionsRecordEmpty creates path empty and exclusively. Windows
// has no per-component no-follow open here, so the folder is checked again
// after the create; if it now resolves elsewhere (a junction or link was
// swapped in), the empty file just made is removed, only after lstat at
// the path confirms it is the same file it created, and an error returned.
// A swap and swap-back between the two checks is not detected.
func createDecisionsRecordEmpty(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	made, statErr := f.Stat()
	f.Close()
	if p := control.DecisionsRecordFolderProblem(filepath.Dir(path)); p != "" {
		if now, err := os.Lstat(path); statErr == nil && err == nil && os.SameFile(made, now) {
			os.Remove(path)
		}
		return errors.New(p)
	}
	return nil
}
