//go:build darwin || linux

package admission

import (
	"os"
	"syscall"
)

func openFile(path string, write, create bool) (*os.File, error) {
	flags := os.O_RDONLY
	if write {
		flags = os.O_RDWR
	}
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	return os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
}
func safeLeaf(*os.File) error { return nil }

// Unix Lstat snapshots inode identity eagerly.
func leafInfo(path string) (os.FileInfo, error) { return os.Lstat(path) }
