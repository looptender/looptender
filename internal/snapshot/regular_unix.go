//go:build unix

package snapshot

import (
	"os"
	"syscall"
)

func refusedBeforeOpening(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.Mode().IsRegular()
}

func openWithoutWaiting(path string) (*os.File, error) {
	return openFileWithoutWaiting(path, os.O_RDONLY, 0)
}

func openFileWithoutWaiting(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag|syscall.O_NONBLOCK|syscall.O_NOCTTY, perm)
}
