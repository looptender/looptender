//go:build unix

package lock

import (
	"os"
	"syscall"
)

func openInspection(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
