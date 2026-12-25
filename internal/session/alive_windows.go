package session

import (
	"errors"
	"os"

	"github.com/looptender/looptender/internal/snapshot"
	"golang.org/x/sys/windows"
)

func alive(pid int) bool {
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(process)
	event, err := windows.WaitForSingleObject(process, 0)
	return err != nil || event != windows.WAIT_OBJECT_0
}

func ownedByMe(os.FileInfo) bool { return true }

func heldByOther(path string) bool {
	f, err := snapshot.Open(path)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	defer f.Close()
	handle := windows.Handle(f.Fd())
	if err := windows.LockFileEx(handle, windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}); err != nil {
		return true
	}
	_ = windows.UnlockFileEx(handle, 0, 1, 0, &windows.Overlapped{})
	return false
}
