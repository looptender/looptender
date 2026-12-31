//go:build !unix && !windows

package snapshot

import "os"

func refusedBeforeOpening(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.Mode().IsRegular()
}

func openWithoutWaiting(path string) (*os.File, error) { return os.Open(path) }

func openFileWithoutWaiting(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag, perm)
}
