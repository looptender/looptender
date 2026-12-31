package main

import (
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func madeAt(path string) string {
	var s unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_BTIME, &s) != nil || s.Mask&unix.STATX_BTIME == 0 {
		return ""
	}
	return fmt.Sprintf(":%d.%09d", s.Btime.Sec, s.Btime.Nsec)
}

func changedAt(s *syscall.Stat_t) time.Time { return time.Unix(s.Ctim.Unix()) }
