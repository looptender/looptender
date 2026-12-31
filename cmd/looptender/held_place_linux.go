package main

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

func createdAt(path string, _ *syscall.Stat_t) string {
	var s unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_BTIME, &s) != nil || s.Mask&unix.STATX_BTIME == 0 || s.Btime.Sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d.%09d", s.Btime.Sec, s.Btime.Nsec)
}
