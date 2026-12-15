//go:build unix

package main

import (
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

type agreementPinnedFolder struct {
	fd    int
	limit int
}

func agreementFolderErr(err error) error {
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		return errAgreementLinkedFolder
	}
	return err
}

func agreementNoCheckoutAt(fd int) error {
	var st unix.Stat_t
	err := unix.Fstatat(fd, ".git", &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return errAgreementCheckout
	}
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

func openAgreementFolder(path string, create bool) (agreementFolder, error) {
	return openPinnedFolder("/", path, create, agreementReadLimit)
}

func openPinnedFolder(base, path string, create bool, limit int) (agreementFolder, error) {
	rel, err := pinnedRelative(base, path)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(base, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" {
			continue
		}
		if err := agreementNoCheckoutAt(fd); err != nil {
			unix.Close(fd)
			return nil, err
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) && create {
			if merr := unix.Mkdirat(fd, part, 0o700); merr != nil && !errors.Is(merr, unix.EEXIST) {
				unix.Close(fd)
				return nil, merr
			}
			next, err = unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		unix.Close(fd)
		if err != nil {
			return nil, agreementFolderErr(err)
		}
		fd = next
	}
	if err := agreementNoCheckoutAt(fd); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &agreementPinnedFolder{fd: fd, limit: limit}, nil
}

func (f *agreementPinnedFolder) mkdir(name string) error {
	if err := unix.Mkdirat(f.fd, name, 0o700); err != nil {
		return err
	}
	fd, err := unix.Openat(f.fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return agreementFolderErr(err)
	}
	unix.Close(fd)
	return nil
}

func (f *agreementPinnedFolder) close() { unix.Close(f.fd) }

func (f *agreementPinnedFolder) read(name string) ([]byte, error) {
	fd, err := unix.Openat(f.fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ELOOP) {
		return nil, errAgreementNotRegular
	}
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errAgreementNotRegular
	}
	var out []byte
	buf := make([]byte, 8192)
	for {
		n, err := unix.Read(fd, buf)
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			return out, nil
		}
		out = append(out, buf[:n]...)
		if len(out) > f.limit {
			return nil, errAgreementTooLarge
		}
	}
}

func (f *agreementPinnedFolder) usable(name string) error { return f.notRegular(name) }

func (f *agreementPinnedFolder) notRegular(name string) error {
	var st unix.Stat_t
	err := unix.Fstatat(f.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return errAgreementNotRegular
	}
	return nil
}

func (f *agreementPinnedFolder) temp(name string, data []byte) (string, error) {
	tmp := "." + name + "-" + agreementTempSuffix()
	fd, err := unix.Openat(f.fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return "", err
	}
	werr := agreementWriteAll(func(b []byte) (int, error) { return unix.Write(fd, b) }, data)
	serr := unix.Fsync(fd)
	cerr := unix.Close(fd)
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = unix.Unlinkat(f.fd, tmp, 0)
		return "", err
	}
	return tmp, nil
}

func (f *agreementPinnedFolder) replace(name string, data []byte) error {
	if err := f.notRegular(name); err != nil {
		return err
	}
	tmp, err := f.temp(name, data)
	if err != nil {
		return err
	}
	if err := unix.Renameat(f.fd, tmp, f.fd, name); err != nil {
		_ = unix.Unlinkat(f.fd, tmp, 0)
		return err
	}
	_ = unix.Fsync(f.fd)
	return nil
}

func (f *agreementPinnedFolder) publish(name string, data []byte) (bool, error) {
	tmp, err := f.temp(name, data)
	if err != nil {
		return false, err
	}
	defer unix.Unlinkat(f.fd, tmp, 0)
	err = unix.Linkat(f.fd, tmp, f.fd, name, 0)
	if errors.Is(err, unix.EEXIST) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_ = unix.Fsync(f.fd)
	return true, nil
}

func (f *agreementPinnedFolder) lock(name string) (func(), error) {
	fd, err := unix.Openat(f.fd, name, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if errors.Is(err, unix.ELOOP) {
		return nil, errAgreementNotRegular
	}
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		return nil, errors.Join(errAgreementNotRegular, err)
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errAgreementBusy
		}
		return nil, err
	}
	return func() {
		_ = unix.Flock(fd, unix.LOCK_UN)
		unix.Close(fd)
	}, nil
}
