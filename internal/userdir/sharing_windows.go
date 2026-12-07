//go:build windows

package userdir

import (
	"errors"
	"syscall"
)

func isSharingViolation(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == 32 || errno == 33)
}
