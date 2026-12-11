//go:build darwin

package main

import (
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestAThreadGoneBetweenListAndReadIsNotYetParked(t *testing.T) {
	old := procInfo
	t.Cleanup(func() { procInfo = old })
	gone := func(listErr error) func(int, int, uint64, unsafe.Pointer, uintptr) (int, error) {
		return func(pid, flavor int, arg uint64, buf unsafe.Pointer, size uintptr) (int, error) {
			if flavor == procPIDListThreads {
				if listErr != nil {
					return 0, listErr
				}
				return 8, nil
			}
			return 0, unix.ESRCH
		}
	}
	procInfo = gone(nil)
	if parked, err := helperParkedAtExec(1); parked || err != nil {
		t.Fatalf("a thread that vanished after the list: parked=%v err=%v, want not parked and no error", parked, err)
	}
	procInfo = gone(unix.ESRCH)
	if _, err := helperParkedAtExec(1); !errors.Is(err, unix.ESRCH) {
		t.Fatalf("a process that is gone must still be an error, got %v", err)
	}
}
