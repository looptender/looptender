package main

import (
	"os"

	"golang.org/x/sys/unix"
)

const darwinFIONREAD = 0x4004667f

func ttyPendingInput(f *os.File) (int, bool) {
	n, err := unix.IoctlGetInt(int(f.Fd()), darwinFIONREAD)
	return n, err == nil
}

func ttyFlushInput(f *os.File) bool {
	return unix.IoctlSetPointerInt(int(f.Fd()), unix.TIOCFLUSH, unix.TCIFLUSH) == nil
}
