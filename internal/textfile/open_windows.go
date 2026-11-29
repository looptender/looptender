package textfile

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

type windowsCalls struct {
	create     func(*uint16, uint32, uint32, *windows.SecurityAttributes, uint32, uint32, windows.Handle) (windows.Handle, error)
	fileType   func(windows.Handle) (uint32, error)
	attributes func(windows.Handle) (uint32, error)
	close      func(windows.Handle) error
	wrap       func(windows.Handle, string) inputFile
}

func openRegular(path string) (inputFile, error) {
	return openWindowsMode(path, nativeWindowsCalls(), false)
}

func openRegularNoFollow(path string) (inputFile, error) {
	return openWindowsMode(path, nativeWindowsCalls(), true)
}

func nativeWindowsCalls() windowsCalls {
	return windowsCalls{
		create: windows.CreateFile, fileType: windows.GetFileType, close: windows.CloseHandle,
		attributes: func(h windows.Handle) (uint32, error) {
			var info windows.ByHandleFileInformation
			err := windows.GetFileInformationByHandle(h, &info)
			return info.FileAttributes, err
		},
		wrap: func(h windows.Handle, name string) inputFile { return os.NewFile(uintptr(h), name) },
	}
}

func openWindows(path string, calls windowsCalls) (inputFile, error) {
	return openWindowsMode(path, calls, false)
}

func openWindowsMode(path string, calls windowsCalls, noFollow bool) (inputFile, error) {
	name, err := windowsPath(path)
	if err != nil {
		return nil, ErrOpen
	}
	// No creation, inheritance, WaitNamedPipe, retry or second pathname open.
	// Follow symlinks; allow normal replacement while retaining this handle.
	flags := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if noFollow {
		flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	h, err := calls.create(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return nil, acquisitionError(err)
	}
	kind, err := calls.fileType(h)
	if err != nil || kind != windows.FILE_TYPE_DISK {
		refusal := ErrNotRegular
		if err != nil {
			refusal = ErrStat
		}
		if calls.close(h) != nil {
			refusal = errors.Join(refusal, ErrClose)
		}
		return nil, refusal
	}
	if noFollow {
		attrs, err := calls.attributes(h)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			refusal := ErrNotRegular
			if err != nil {
				refusal = ErrStat
			}
			if calls.close(h) != nil {
				refusal = errors.Join(refusal, ErrClose)
			}
			return nil, refusal
		}
	}
	// Disk type alone is insufficient. readRegular checks this same handle's
	// metadata for a regular non-directory file before any content read.
	return calls.wrap(h, path), nil
}

// Match os.Open's long-path support before calling the native API directly.
func windowsPath(path string) (*uint16, error) {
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
	return windows.UTF16PtrFromString(absolute)
}
