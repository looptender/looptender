//go:build windows

package admission

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const supported = true

var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var lockFileEx = kernel32.NewProc("LockFileEx")
var unlockFileEx = kernel32.NewProc("UnlockFileEx")

const lockViolation = syscall.Errno(33)

func openFile(path string, write, create bool) (*os.File, error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	access := uint32(syscall.GENERIC_READ)
	if write {
		access |= syscall.GENERIC_WRITE
	}
	disposition := uint32(syscall.OPEN_EXISTING)
	if create {
		disposition = syscall.CREATE_NEW
	}
	h, e := syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, disposition, syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(h), path), nil
}
func safeLeaf(f *os.File) error {
	var st syscall.ByHandleFileInformation
	if e := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &st); e != nil {
		return e
	}
	if st.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return ErrUnknown
	}
	return nil
}
func take(f *os.File) error {
	var ol syscall.Overlapped
	r, _, e := lockFileEx.Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&ol)))
	if r != 0 {
		return nil
	}
	if errors.Is(e, lockViolation) {
		return ErrBusy
	}
	return e
}
func drop(f *os.File) error {
	var ol syscall.Overlapped
	r, _, e := unlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&ol)))
	if r != 0 {
		return nil
	}
	return e
}
func pending(f *os.File) (bool, error) {
	var b [1]byte
	n, e := f.ReadAt(b[:], 0)
	if errors.Is(e, lockViolation) {
		return true, nil
	}
	if e != nil || n != 1 {
		return false, ErrUnknown
	}
	if b[0] != sentinel {
		return false, ErrCorrupt
	}
	return false, nil
}

// leafInfo must capture identity now, not when a later SameFile call reopens
// this path. Windows os.Lstat may defer loading the volume/file index until
// then; a replacement could make both comparisons describe the new object.
// File.Stat uses GetFileInformationByHandle and captures the identity eagerly.
func leafInfo(path string) (os.FileInfo, error) {
	return metadataInfo(path, openMetadata, (*os.File).Close)
}
func metadataInfo(path string, open func(string) (*os.File, error), close func(*os.File) error) (os.FileInfo, error) {
	f, e := open(path)
	if e != nil {
		return nil, e
	}
	st, statErr := f.Stat()
	leafErr := safeLeaf(f)
	closeErr := close(f)
	if e := errors.Join(statErr, leafErr, closeErr); e != nil {
		return nil, e
	}
	return st, nil
}
func openMetadata(path string) (*os.File, error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	const readAttributes = 0x80
	h, e := syscall.CreateFile(p, readAttributes, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(h), path), nil
}
