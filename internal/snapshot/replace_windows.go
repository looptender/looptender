package snapshot

import (
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var setSnapshotInformation = syscall.NewLazyDLL("kernel32.dll").NewProc("SetFileInformationByHandle")

const (
	snapshotDeleteAccess    = 0x00010000
	snapshotReadAttributes  = 0x80
	snapshotRenameInfoEx    = 22
	snapshotReplaceExisting = 0x1
	snapshotPOSIXSemantics  = 0x2
)

type snapshotRenameInfo struct {
	Flags          uint32
	RootDirectory  syscall.Handle
	FileNameLength uint32
	FileName       [32768]uint16
}

func ReplaceStrict(source, target string) error {
	return replaceSnapshotWith(source, target, setSnapshotRename, time.Sleep)
}

func Replace(source, target string) error {
	return replaceWithFallback(source, target, setSnapshotRename, time.Sleep)
}

func replaceWithFallback(source, target string, set func(syscall.Handle, *snapshotRenameInfo, uint32) error, sleep func(time.Duration)) error {
	marker, err := holdMarker(target)
	if err != nil {
		return err
	}
	defer marker.Close()
	err = renameSnapshotWith(source, target, set, sleep)
	if err == nil || !renameUnsupported(err) {
		return err
	}
	return retryReplacing(func() error { return os.Rename(source, target) }, heldByAnother, sleep)
}

func renameUnsupported(err error) bool {
	var code syscall.Errno
	if !errors.As(err, &code) {
		return false
	}
	switch code {
	case 1, 50, 87, 120:
		return true
	}
	return false
}

func replaceSnapshotWith(source, target string, set func(syscall.Handle, *snapshotRenameInfo, uint32) error, sleep func(time.Duration)) error {
	marker, err := holdMarker(target)
	if err != nil {
		return err
	}
	defer marker.Close()
	return renameSnapshotWith(source, target, set, sleep)
}

func renameSnapshotWith(source, target string, set func(syscall.Handle, *snapshotRenameInfo, uint32) error, sleep func(time.Duration)) error {
	wrap := func(err error) error { return &os.LinkError{Op: "rename", Old: source, New: target, Err: err} }
	from, err := snapshotWindowsPath(source)
	if err != nil {
		return wrap(err)
	}
	to, err := snapshotWindowsPath(target)
	if err != nil {
		return wrap(err)
	}
	info := &snapshotRenameInfo{Flags: snapshotReplaceExisting | snapshotPOSIXSemantics}
	if len(to) > len(info.FileName) {
		return wrap(syscall.ENAMETOOLONG)
	}
	copy(info.FileName[:], to)
	info.FileNameLength = uint32((len(to) - 1) * 2)
	size := uint32(unsafe.Offsetof(info.FileName)) + uint32(len(to)*2)
	var openErr error
	err = retryReplacing(func() error {
		handle, err := syscall.CreateFile(&from[0], snapshotDeleteAccess|syscall.SYNCHRONIZE,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
			nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			openErr = err
			return err
		}
		openErr = nil
		defer syscall.CloseHandle(handle)
		return set(handle, info, size)
	}, heldByAnother, sleep)
	if err != nil && openErr != nil {
		return &os.LinkError{Op: "open staging file for rename", Old: source, New: target, Err: err}
	}
	if err != nil {
		return wrap(err)
	}
	return nil
}

func setSnapshotRename(handle syscall.Handle, info *snapshotRenameInfo, size uint32) error {
	if err := setSnapshotInformation.Find(); err != nil {
		return err
	}
	result, _, err := setSnapshotInformation.Call(uintptr(handle), snapshotRenameInfoEx, uintptr(unsafe.Pointer(info)), uintptr(size))
	if result == 0 {
		if err == syscall.Errno(0) {
			return syscall.EINVAL
		}
		return err
	}
	return nil
}

func ReplaceAtomic(source, target string) error {
	return renameSnapshotWith(source, target, setSnapshotRename, time.Sleep)
}

func MoveUnlessRegular(source, target string) error {
	wrap := func(err error) error { return &os.LinkError{Op: "rename", Old: source, New: target, Err: err} }
	from, err := snapshotWindowsPath(source)
	if err != nil {
		return wrap(err)
	}
	to, err := snapshotWindowsPath(target)
	if err != nil {
		return wrap(err)
	}
	handle, err := syscall.CreateFile(&from[0], snapshotDeleteAccess|syscall.SYNCHRONIZE|snapshotReadAttributes,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return wrap(err)
	}
	file := os.NewFile(uintptr(handle), source)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return wrap(err)
	}
	if info.Mode().IsRegular() {
		return nil
	}
	rename := &snapshotRenameInfo{Flags: snapshotPOSIXSemantics}
	if len(to) > len(rename.FileName) {
		return wrap(syscall.ENAMETOOLONG)
	}
	copy(rename.FileName[:], to)
	rename.FileNameLength = uint32((len(to) - 1) * 2)
	if err := setSnapshotRename(handle, rename, uint32(unsafe.Offsetof(rename.FileName))+uint32(len(to)*2)); err != nil {
		return wrap(err)
	}
	return nil
}
