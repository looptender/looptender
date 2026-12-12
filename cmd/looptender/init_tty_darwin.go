package main

import (
	"os"

	"golang.org/x/sys/unix"
)

const darwinFIONREAD = 0x4004667f

func ttyPendingInput(f *os.File) int {
	n, err := unix.IoctlGetInt(int(f.Fd()), darwinFIONREAD)
	if err != nil {
		return 0
	}
	return n
}

func ttyFlushInput(f *os.File) {
	_ = unix.IoctlSetPointerInt(int(f.Fd()), unix.TIOCFLUSH, unix.TCIFLUSH)
}
