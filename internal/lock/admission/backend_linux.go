//go:build linux

package admission

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

const supported = true

func ofd(f *os.File, cmd int, typ int16) (unix.Flock_t, error) {
	q := unix.Flock_t{Type: typ, Whence: 0, Start: 0, Len: 1}
	e := unix.FcntlFlock(f.Fd(), cmd, &q)
	if errors.Is(e, unix.EINVAL) || errors.Is(e, unix.ENOSYS) || errors.Is(e, unix.EOPNOTSUPP) {
		return q, ErrUnsupported
	}
	return q, e
}
func take(f *os.File) error {
	_, e := ofd(f, unix.F_OFD_SETLK, unix.F_WRLCK)
	if errors.Is(e, unix.EAGAIN) {
		return ErrBusy
	}
	return e
}
func drop(f *os.File) error { _, e := ofd(f, unix.F_OFD_SETLK, unix.F_UNLCK); return e }
func pending(f *os.File) (bool, error) {
	q, e := ofd(f, unix.F_OFD_GETLK, unix.F_WRLCK)
	if e != nil {
		return false, e
	}
	switch q.Type {
	case unix.F_UNLCK:
		return false, nil
	case unix.F_WRLCK, unix.F_RDLCK:
		return true, nil
	default:
		return false, ErrUnknown
	}
}
