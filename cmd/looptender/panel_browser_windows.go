package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	assocIsProtocol = 0x1000
	assocExecutable = 2
)

var (
	assocQueryString    = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")
	errNoWindowsBrowser = errors.New("the default web browser could not be determined")
)

var panelWindowsBrowser = func(scheme string) (string, error) {
	if windows.GetCurrentProcessToken().IsElevated() {
		return "", errors.New("this terminal runs as administrator, and a browser started from it would too")
	}
	return panelWindowsHandler(scheme)
}

func panelWindowsHandler(scheme string) (string, error) {
	name, err := windows.UTF16PtrFromString(scheme)
	if err != nil {
		return "", errNoWindowsBrowser
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil || assocQueryString.Find() != nil {
		return "", errNoWindowsBrowser
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	result, _, _ := assocQueryString.Call(assocIsProtocol, assocExecutable, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)))
	if result != 0 {
		return "", errNoWindowsBrowser
	}
	program := windows.UTF16ToString(buffer)
	system, err := windows.GetSystemWindowsDirectory()
	if err != nil || !filepath.IsAbs(program) || filepath.Clean(program) != program || !strings.EqualFold(filepath.Ext(program), ".exe") {
		return "", errNoWindowsBrowser
	}
	if strings.HasPrefix(strings.ToLower(program), strings.ToLower(system)+`\`) {
		return "", errNoWindowsBrowser
	}
	if info, err := os.Stat(program); err != nil || !info.Mode().IsRegular() {
		return "", errNoWindowsBrowser
	}
	return program, nil
}
