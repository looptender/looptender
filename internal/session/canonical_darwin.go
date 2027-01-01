//go:build darwin

package session

import (
	"syscall"
	"unsafe"
)

func canonical(path string) string {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return path
	}
	defer syscall.Close(fd)
	const fGetPath = 50
	buf := make([]byte, 1024)
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), fGetPath, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return path
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return path
}
