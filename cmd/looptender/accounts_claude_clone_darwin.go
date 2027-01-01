package main

import (
	"golang.org/x/sys/unix"
	"os"
)

func cloneClaudeFile(f *os.File, dst string) bool {
	return unix.Fclonefileat(int(f.Fd()), unix.AT_FDCWD, dst, 0) == nil
}
