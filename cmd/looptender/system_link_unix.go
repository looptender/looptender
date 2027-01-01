//go:build unix

package main

import (
	"os"
	"slices"
	"syscall"

	"github.com/looptender/looptender/internal/snapshot"
)

var systemFolders = []string{"/var", "/private", "/private/var", "/usr", "/run"}

func onlySystemWrites(dir string) bool {
	if os.Getuid() == 0 {
		return slices.Contains(systemFolders, dir)
	}
	info, err := snapshot.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && owner.Uid == 0
}
