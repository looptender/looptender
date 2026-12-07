package runner

import (
	"syscall"
	"time"
	"unsafe"
)

func bootTime() (time.Time, bool) {
	if unsafe.Sizeof(uintptr(0)) < 8 {
		return time.Time{}, false
	}
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetTickCount64")
	if proc.Find() != nil {
		return time.Time{}, false
	}
	up, _, _ := proc.Call()
	if up == 0 {
		return time.Time{}, false
	}
	return time.Now().Add(-time.Duration(up) * time.Millisecond), true
}
