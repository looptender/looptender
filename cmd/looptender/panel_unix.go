//go:build unix

package main

import (
	"os"
	"strconv"
	"syscall"
)

func panelRestrictUmask() (restore func()) {
	previous := syscall.Umask(0o077)
	return func() { syscall.Umask(previous) }
}

func panelCloseInheritedOnExec() {
	limit := 4096
	var rl syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl) == nil && rl.Cur > 0 && rl.Cur < uint64(limit) {
		limit = int(rl.Cur)
	}
	if entries, err := os.ReadDir("/dev/fd"); err == nil {
		for _, e := range entries {
			if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 {
				syscall.CloseOnExec(fd)
			}
		}
		return
	}
	for fd := 3; fd < limit; fd++ {
		syscall.CloseOnExec(fd)
	}
}
