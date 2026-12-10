//go:build darwin

package main

import (
	"os"
	"syscall"
)

func studioFileChangeTime(info os.FileInfo) int64 {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	return st.Ctimespec.Nano()
}
