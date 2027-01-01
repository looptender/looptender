//go:build darwin

package heldport

import (
	"syscall"
	"unsafe"
)

//go:cgo_import_dynamic libc_launch_activate_socket launch_activate_socket "/usr/lib/libSystem.B.dylib"

//go:linkname syscall_syscall syscall.syscall
func syscall_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

var libc_launch_activate_socket_trampoline_addr uintptr

func activate(name string) ([]int, error) {
	cname, err := syscall.BytePtrFromString(name)
	if err != nil {
		return nil, err
	}
	var fds *int32
	var n uintptr
	code, _, _ := syscall_syscall(libc_launch_activate_socket_trampoline_addr, uintptr(unsafe.Pointer(cname)), uintptr(unsafe.Pointer(&fds)), uintptr(unsafe.Pointer(&n)))
	if code != 0 {
		return nil, syscall.Errno(int32(code))
	}
	out := make([]int, 0, n)
	for _, fd := range unsafe.Slice(fds, n) {
		out = append(out, int(fd))
	}
	return out, nil
}
