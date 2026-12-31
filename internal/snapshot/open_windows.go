package snapshot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func Open(path string) (*os.File, error) {
	f, err := openShared(path, "open", syscall.GENERIC_READ, syscall.FILE_ATTRIBUTE_NORMAL, heldByAnother)
	if err != nil {
		return nil, err
	}
	return onDisk(f, path)
}

func OpenRecord(path string) (*os.File, error) {
	retry, marked := recordRetryState(path)
	f, err := openShared(path, "open", syscall.GENERIC_READ, syscall.FILE_ATTRIBUTE_NORMAL, retry)
	if err != nil {
		return nil, recordReadError(path, err, *marked)
	}
	return onDisk(f, path)
}

const fileReadAttributes = 0x80

func Lstat(path string) (os.FileInfo, error) { return lstatWith(path, heldByAnother) }

func Stat(path string) (os.FileInfo, error) {
	info, err := Lstat(path)
	if err != nil {
		return nil, err
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return info, nil
	}
	info, err = os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, info) {
		return nil, &os.PathError{Op: "stat", Path: path, Err: errors.New("file identity unavailable")}
	}
	return info, nil
}

func LstatRecord(path string) (os.FileInfo, error) {
	retry, marked := recordRetryState(path)
	info, err := lstatWith(path, retry)
	return info, recordReadError(path, err, *marked)
}

func lstatWith(path string, retry func(error) bool) (os.FileInfo, error) {
	f, err := openShared(path, "lstat", fileReadAttributes, syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, retry)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

func openShared(path, op string, access, flags uint32, retry func(error) bool) (*os.File, error) {
	name, err := snapshotWindowsPath(path)
	if err != nil {
		return nil, &os.PathError{Op: op, Path: path, Err: err}
	}
	handle, err := openWithRetry(func() (syscall.Handle, error) {
		return syscall.CreateFile(&name[0], access,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
			nil, syscall.OPEN_EXISTING, flags, 0)
	}, retry, time.Sleep)
	if err != nil {
		return nil, &os.PathError{Op: op, Path: path, Err: err}
	}
	file := os.NewFile(uintptr(handle), path)
	if file == nil {
		_ = syscall.CloseHandle(handle)
		return nil, &os.PathError{Op: op, Path: path, Err: syscall.EINVAL}
	}
	return file, nil
}

const retryBudget = 250 * time.Millisecond

const maxRetryDelay = 25 * time.Millisecond

func openWithRetry(open func() (syscall.Handle, error), retry func(error) bool, sleep func(time.Duration)) (syscall.Handle, error) {
	var handle syscall.Handle
	err := retryReplacing(func() error {
		var err error
		handle, err = open()
		return err
	}, retry, sleep)
	return handle, err
}

func retryReplacing(try func() error, retry func(error) bool, sleep func(time.Duration)) error {
	delay := 2 * time.Millisecond
	var slept time.Duration
	for {
		err := try()
		if err == nil || !retry(err) || slept >= retryBudget {
			return err
		}
		sleep(delay)
		slept += delay
		delay = min(delay*2, maxRetryDelay)
	}
}

func heldByAnother(err error) bool {
	var code syscall.Errno
	return errors.As(err, &code) && (code == syscall.ERROR_ACCESS_DENIED || code == 32)
}

func markerFor(path string) string { return path + markerSuffix }

func ensureMarker(target string) error {
	m := markerFor(target)
	f, err := os.OpenFile(m, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(m)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return fmt.Errorf("invalid record marker: %s", m)
	}
	return nil
}

func holdMarker(target string) (*os.File, error) {
	if err := ensureMarker(target); err != nil {
		return nil, err
	}
	path := markerFor(target)
	name, err := snapshotWindowsPath(path)
	if err != nil {
		return nil, err
	}
	handle, err := openWithRetry(func() (syscall.Handle, error) {
		return syscall.CreateFile(&name[0], syscall.GENERIC_READ,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING,
			syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	}, heldByAnother, time.Sleep)
	if err != nil {
		return nil, &os.PathError{Op: "hold record marker", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(handle), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		f.Close()
		return nil, fmt.Errorf("invalid record marker: %s", path)
	}
	return f, nil
}

func Remove(path string) error { return removeRecordWith(path, os.Remove) }

func removeRecordWith(path string, remove func(string) error) error {
	return removeRecordObserved(path, remove, nil)
}

func removeRecordObserved(path string, remove func(string) error, beforeGuard func()) error {
	before, beforeErr := Lstat(path)
	if beforeErr != nil && !errors.Is(beforeErr, os.ErrNotExist) {
		return beforeErr
	}
	if err := ensureMarker(path); err != nil {
		return err
	}
	markerPath := markerFor(path)
	expected, err := Lstat(markerPath)
	if err != nil {
		return err
	}
	if !expected.Mode().IsRegular() || expected.Size() != 0 {
		return fmt.Errorf("invalid record marker: %s", markerPath)
	}
	if beforeGuard != nil {
		beforeGuard()
	}
	name, err := snapshotWindowsPath(markerPath)
	if err != nil {
		return err
	}
	handle, err := openWithRetry(func() (syscall.Handle, error) {
		return syscall.CreateFile(&name[0], syscall.GENERIC_READ|snapshotDeleteAccess,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING,
			syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	}, heldByAnother, time.Sleep)
	if err != nil {
		return &os.PathError{Op: "hold marker for removal", Path: markerPath, Err: err}
	}
	marker := os.NewFile(uintptr(handle), markerPath)
	defer marker.Close()
	info, err := marker.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 || !os.SameFile(expected, info) {
		return fmt.Errorf("record marker changed or invalid: %s", markerPath)
	}
	current, currentErr := Lstat(path)
	if currentErr != nil && !errors.Is(currentErr, os.ErrNotExist) {
		return currentErr
	}
	beforeMissing, currentMissing := errors.Is(beforeErr, os.ErrNotExist), errors.Is(currentErr, os.ErrNotExist)
	if beforeMissing != currentMissing || (!beforeMissing && !os.SameFile(before, current)) {
		return fmt.Errorf("record changed before removal: %s", path)
	}
	err = remove(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	disposition := byte(1)
	result, _, deleteErr := setSnapshotInformation.Call(uintptr(handle), 4, uintptr(unsafe.Pointer(&disposition)), 1)
	if result == 0 {
		if deleteErr == syscall.Errno(0) {
			deleteErr = syscall.EINVAL
		}
		return &os.PathError{Op: "remove record marker", Path: markerPath, Err: deleteErr}
	}
	if closeErr := marker.Close(); closeErr != nil {
		return closeErr
	}
	return err
}

func recordReadError(path string, err error, marked bool) error {
	if errors.Is(err, os.ErrNotExist) && marked {
		return &os.PathError{Op: "read record", Path: path, Err: errors.New("record unavailable after replacement wait")}
	}
	return err
}

func recordRetry(path string) func(error) bool {
	retry, _ := recordRetryState(path)
	return retry
}

func recordRetryState(path string) (func(error) bool, *bool) {
	checked, present := false, false
	return func(err error) bool {
		if heldByAnother(err) {
			return true
		}
		var code syscall.Errno
		if !errors.As(err, &code) || code != syscall.ERROR_FILE_NOT_FOUND {
			return false
		}
		if !checked {
			_, merr := os.Lstat(markerFor(path))
			checked, present = true, !errors.Is(merr, os.ErrNotExist)
		}
		return present
	}, &present
}

func snapshotWindowsPath(path string) ([]uint16, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if len(absolute) >= 248 && !strings.HasPrefix(absolute, `\\?\`) && !strings.HasPrefix(absolute, `\\.\`) {
		if strings.HasPrefix(absolute, `\\`) {
			absolute = `\\?\UNC\` + absolute[2:]
		} else {
			absolute = `\\?\` + absolute
		}
	}
	return syscall.UTF16FromString(absolute)
}
