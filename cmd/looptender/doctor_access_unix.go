//go:build darwin || linux

package main

import (
	"os"
	"syscall"
)

func doctorOSAccess(path string, mode uint32) error {
	if os.Getuid() == 0 || os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid() {
		return errAccessUnavailable
	}
	return syscall.Access(path, mode)
}
