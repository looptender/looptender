//go:build darwin

package admission

import (
	"errors"
	"os"
	"syscall"
)

const supported = true

func take(f *os.File) error {
	e := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(e, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	return e
}
func drop(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
func pending(f *os.File) (bool, error) {
	q := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: 0}
	if e := syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &q); e != nil {
		return false, e
	}
	switch q.Type {
	case syscall.F_UNLCK:
		return false, nil
	case syscall.F_WRLCK, syscall.F_RDLCK:
		return true, nil
	default:
		return false, ErrUnknown
	}
}
