package main

import (
	"errors"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	peerSameAccount    = -1
	peerAnotherAccount = 0
	peerMaxEnvironment = 4 << 20
)

type terminalPeerProcess struct{}

var studioTerminalProcesses peerProcess = terminalPeerProcess{}

type peerBasicInformation struct {
	exitStatus, block, affinity, priority, pid, parent uintptr
}

func peerOpen(pid int, access uint32) (windows.Handle, error) {
	return windows.OpenProcess(access, false, uint32(pid))
}

func peerBasic(process windows.Handle) (peerBasicInformation, error) {
	var info peerBasicInformation
	err := windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil)
	return info, err
}

func peerStarted(process windows.Handle) (int64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return created.Nanoseconds(), nil
}

func peerSameUser(process windows.Handle) (bool, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return false, err
	}
	defer token.Close()
	theirs, err := token.GetTokenUser()
	if err != nil {
		return false, err
	}
	ours, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	return theirs.User.Sid.Equals(ours.User.Sid), nil
}

func (terminalPeerProcess) parent(pid int) (int, int, error) {
	process, err := peerOpen(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return 0, peerAnotherAccount, nil
	}
	if err != nil {
		return 0, 0, err
	}
	defer windows.CloseHandle(process)
	same, err := peerSameUser(process)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return 0, peerAnotherAccount, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if !same {
		return 0, peerAnotherAccount, nil
	}
	info, err := peerBasic(process)
	if err != nil {
		return 0, 0, err
	}
	started, err := peerStarted(process)
	if err != nil {
		return 0, 0, err
	}
	return peerLiveParent(int(info.parent), started), peerSameAccount, nil
}

func peerLiveParent(pid int, childStarted int64) int {
	process, err := peerOpen(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return 0
	}
	if err != nil {
		return pid
	}
	defer windows.CloseHandle(process)
	if started, err := peerStarted(process); err == nil && started > childStarted {
		return 0
	}
	return pid
}

func (terminalPeerProcess) environ(pid int) ([]string, error) {
	process, err := peerOpen(pid, windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(process)
	info, err := peerBasic(process)
	if err != nil {
		return nil, err
	}
	var layout windows.PEB
	var fields windows.RTL_USER_PROCESS_PARAMETERS
	parameters, err := peerReadPointer(process, info.block+unsafe.Offsetof(layout.ProcessParameters))
	if err != nil {
		return nil, err
	}
	start, err := peerReadPointer(process, parameters+unsafe.Offsetof(fields.Environment))
	if err != nil {
		return nil, err
	}
	size, err := peerReadPointer(process, parameters+unsafe.Offsetof(fields.EnvironmentSize))
	if err != nil {
		return nil, err
	}
	if start == 0 || size < 2 || size > peerMaxEnvironment {
		return nil, errors.New("environment unavailable")
	}
	raw := make([]uint16, size/2)
	if err := windows.ReadProcessMemory(process, start, (*byte)(unsafe.Pointer(&raw[0])), uintptr(len(raw)*2), nil); err != nil {
		return nil, err
	}
	return peerEnvironmentEntries(raw), nil
}

func peerReadPointer(process windows.Handle, address uintptr) (uintptr, error) {
	var value uintptr
	err := windows.ReadProcessMemory(process, address, (*byte)(unsafe.Pointer(&value)), unsafe.Sizeof(value), nil)
	return value, err
}

func peerEnvironmentEntries(raw []uint16) []string {
	var out []string
	for start, i := 0, 0; i < len(raw); i++ {
		if raw[i] != 0 {
			continue
		}
		if i == start {
			break
		}
		out = append(out, string(utf16.Decode(raw[start:i])))
		start = i + 1
	}
	return out
}
