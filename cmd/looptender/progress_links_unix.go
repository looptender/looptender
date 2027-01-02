//go:build unix

package main

import (
	"os"
	"syscall"
)

func singleLink(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1
}
