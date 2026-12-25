//go:build unix

package pinneddir

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const ChecksCheckouts = true

type Dir struct{ fd int }

var beforeStep = func(string) {}

func Open(path string, create bool) (*Dir, error) {
	parts, err := components(path)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrUnavailable
	}
	for i, c := range parts {
		beforeStep(c)
		next, err := unix.Openat(fd, c, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) && create && i == len(parts)-1 {
			if merr := unix.Mkdirat(fd, c, 0o700); merr != nil && !errors.Is(merr, unix.EEXIST) {
				unix.Close(fd)
				return nil, ErrUnavailable
			}
			next, err = unix.Openat(fd, c, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		unix.Close(fd)
		if errors.Is(err, unix.ENOENT) {
			return nil, ErrNotExist
		}
		if err != nil {
			return nil, ErrUnavailable
		}
		fd = next
	}
	return &Dir{fd: fd}, nil
}

func (d *Dir) Close() error { return unix.Close(d.fd) }

func (d *Dir) ReadFile(name string, max int64) ([]byte, error) {
	if !validName(name) {
		return nil, ErrUnavailable
	}
	fd, err := unix.Openat(d.fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, ErrNotExist
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, ErrUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, ErrUnavailable
	}
	return b, nil
}

func (d *Dir) WriteFile(name string, data []byte) error {
	if !validName(name) {
		return ErrUnavailable
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return ErrUnavailable
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return ErrUnavailable
	}
	tmp, err := tempName(name)
	if err != nil {
		return ErrUnavailable
	}
	fd, err := unix.Openat(d.fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = unix.Renameat(d.fd, tmp, d.fd, name)
	}
	if err != nil {
		_ = unix.Unlinkat(d.fd, tmp, 0)
		return ErrUnavailable
	}
	return nil
}

func (d *Dir) OpenLock(name string) (*os.File, error) {
	if !validName(name) {
		return nil, ErrUnavailable
	}
	fd, err := unix.Openat(d.fd, name, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	for tries := 0; errors.Is(err, unix.ENOENT) && tries < 20; tries++ {
		fd, err = unix.Openat(d.fd, name, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, ErrUnavailable
	}
	return f, nil
}

func (d *Dir) Remove(name string) error {
	if !validName(name) {
		return ErrUnavailable
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
		return nil
	} else if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return ErrUnavailable
	}
	if err := unix.Unlinkat(d.fd, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return ErrUnavailable
	}
	return nil
}

func (d *Dir) InsideCheckout() (bool, error) {
	fd, err := unix.Dup(d.fd)
	if err != nil {
		return false, ErrUnavailable
	}
	for range 4096 {
		var git unix.Stat_t
		err := unix.Fstatat(fd, ".git", &git, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			unix.Close(fd)
			return true, nil
		}
		if !errors.Is(err, unix.ENOENT) {
			unix.Close(fd)
			return false, ErrUnavailable
		}
		var self, up unix.Stat_t
		if err := unix.Fstat(fd, &self); err != nil {
			unix.Close(fd)
			return false, ErrUnavailable
		}
		parent, err := unix.Openat(fd, "..", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return false, ErrUnavailable
		}
		if err := unix.Fstat(parent, &up); err != nil {
			unix.Close(parent)
			return false, ErrUnavailable
		}
		if up.Dev == self.Dev && up.Ino == self.Ino {
			unix.Close(parent)
			return false, nil
		}
		fd = parent
	}
	unix.Close(fd)
	return false, ErrUnavailable
}
