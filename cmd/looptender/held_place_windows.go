package main

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func fileIdentity(path string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil {
		return ""
	}
	made := ""
	if created := info.CreationTime.Nanoseconds(); created > 0 {
		made = fmt.Sprint(created)
	}
	return fmt.Sprintf("%d:%d-%d:%s", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, made)
}
