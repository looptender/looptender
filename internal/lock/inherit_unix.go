//go:build unix

package lock

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func (l *Lock) KeepAcrossExec() (fd uintptr, restore func(), err error) {
	if l == nil {
		return 0, nil, errors.New("lock not held")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.diagnostic.Revoke()
	if l.f == nil {
		return 0, nil, errors.New("lock not held")
	}
	f := l.f
	fd = f.Fd()
	if _, err := unix.FcntlInt(fd, unix.F_SETFD, 0); err != nil {
		return 0, nil, err
	}
	return fd, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.f == f {
			_, _ = unix.FcntlInt(fd, unix.F_SETFD, unix.FD_CLOEXEC)
		}
	}, nil
}

func Inherit(fd uintptr, path string) (*Lock, error) {
	var opened, named unix.Stat_t
	if err := unix.Fstat(int(fd), &opened); err != nil {
		return nil, errors.New("inherited lock descriptor is not open")
	}
	if err := unix.Stat(path, &named); err != nil || opened.Dev != named.Dev || opened.Ino != named.Ino {
		return nil, errors.New("inherited lock descriptor is not the named lock file")
	}
	if err := unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrHeld
		}
		return nil, err
	}
	unix.CloseOnExec(int(fd))
	return &Lock{f: os.NewFile(fd, path)}, nil
}
