package snapshot

import (
	"os"
	"syscall"
)

func refusedBeforeOpening(string) bool { return false }

func openWithoutWaiting(path string) (*os.File, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	return onDisk(f, path)
}

func onDisk(f *os.File, path string) (*os.File, error) {
	kind, err := syscall.GetFileType(syscall.Handle(f.Fd()))
	if err == nil && kind != syscall.FILE_TYPE_DISK {
		err = notRegular(path)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
