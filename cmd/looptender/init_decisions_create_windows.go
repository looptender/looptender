//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/control"
)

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
