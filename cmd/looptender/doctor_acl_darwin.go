//go:build darwin

package main

import (
	"encoding/binary"
	"runtime"
	"syscall"
	"unsafe"
)

func doctorACLMetadata(path string, _ bool) aclMetadata {
	a := aclMetadata{Supported: true, Format: aclMacOS, Access: aclUnavailable}
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return a
	}
	var attrs [24]byte
	binary.LittleEndian.PutUint16(attrs[:2], 5)
	binary.LittleEndian.PutUint32(attrs[4:8], 0x00400000)
	var header [12]byte
	_, _, errno := syscall.Syscall6(syscall.SYS_GETATTRLIST,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&attrs[0])),
		uintptr(unsafe.Pointer(&header[0])), uintptr(len(header)), 0x4, 0)
	runtime.KeepAlive(p)
	runtime.KeepAlive(attrs)
	runtime.KeepAlive(header)
	if errno != 0 {
		return a
	}
	a.Access = darwinACLHeader(header[:])
	return a
}

func darwinACLHeader(header []byte) string {
	if len(header) != 12 {
		return aclUnavailable
	}
	total := uint64(binary.LittleEndian.Uint32(header[:4]))
	offset := int32(binary.LittleEndian.Uint32(header[4:8]))
	size := uint64(binary.LittleEndian.Uint32(header[8:12]))
	if offset != 8 || total != 12+size {
		return aclUnavailable
	}
	if size == 0 {
		return aclNotReported
	}
	return aclPresent
}
