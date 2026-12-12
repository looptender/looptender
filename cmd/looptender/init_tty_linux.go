package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func ttyPendingInput(f *os.File) (int, bool) {
	n, err := unix.IoctlGetInt(int(f.Fd()), unix.TIOCINQ)
	return n, err == nil
}

func ttyFlushInput(f *os.File) bool {
	return unix.IoctlSetInt(int(f.Fd()), unix.TCFLSH, unix.TCIFLUSH) == nil
}
