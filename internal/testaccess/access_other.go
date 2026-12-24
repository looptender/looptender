//go:build !windows

package testaccess

import (
	"fmt"
	"os"
)

func privateProblem(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		return err.Error()
	}
	want := os.FileMode(0o600)
	if info.IsDir() {
		want = 0o700
	}
	if info.Mode().Perm() != want {
		return fmt.Sprintf("mode %04o, want %04o", info.Mode().Perm(), want)
	}
	return ""
}

func denyWrites(dir string) (func() error, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	return func() error { return os.Chmod(dir, info.Mode().Perm()) }, os.Chmod(dir, 0o500)
}
