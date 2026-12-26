package testask

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

const endWait = 10_000

func Watch(t testing.TB, pid int) (ended func() bool) {
	t.Helper()
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return func() bool { return true }
	}
	if err != nil {
		t.Fatalf("process %d cannot be watched: %v", pid, err)
	}
	t.Cleanup(func() {
		_ = windows.TerminateProcess(process, 1)
		_ = windows.CloseHandle(process)
	})
	return func() bool {
		event, err := windows.WaitForSingleObject(process, endWait)
		return err == nil && event == windows.WAIT_OBJECT_0
	}
}
