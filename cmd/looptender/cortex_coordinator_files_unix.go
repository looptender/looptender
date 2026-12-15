//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/sys/unix"
)

func openCortexDirPinned(path string) (int, error) {
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

func cortexDirHoldsCheckout(fd int) (bool, error) {
	var st unix.Stat_t
	err := unix.Fstatat(fd, ".git", &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return err == nil, err
}

func writeCortexFilesPinned(memDir, subName string, bodies [][2]string, record func(name, outcome string)) error {
	mem, err := openCortexDirPinned(memDir)
	if err != nil {
		return fmt.Errorf("the memory directory: %w", err)
	}
	defer unix.Close(mem)
	if nested, err := cortexDirHoldsCheckout(mem); err != nil || nested {
		return errors.Join(errCortexNestedCheckout, err)
	}
	if err := unix.Mkdirat(mem, subName, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("%s: %w", subName, err)
	}
	sub, err := unix.Openat(mem, subName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("%s is not a directory: %w", subName, err)
	}
	defer unix.Close(sub)
	if nested, err := cortexDirHoldsCheckout(sub); err != nil || nested {
		return errors.Join(errCortexNestedCheckout, err)
	}
	for _, b := range bodies {
		inSub, base := cortexFileParts(b[0])
		dir := mem
		if inSub {
			dir = sub
		}
		outcome, err := createCortexFileAt(dir, base, b[1])
		if err != nil {
			return fmt.Errorf("%s: %w", b[0], err)
		}
		record(b[0], outcome)
	}
	return nil
}

func createCortexFileAt(dir int, name, body string) (string, error) {
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if errors.Is(err, unix.EEXIST) {
		return cortexFileKept, nil
	}
	if err != nil {
		return "", err
	}
	werr := cortexWriteAll(func(b []byte) (int, error) { return unix.Write(fd, b) }, []byte(body))
	cerr := unix.Close(fd)
	if werr != nil || cerr != nil {
		_ = unix.Unlinkat(dir, name, 0)
		return "", errors.Join(werr, cerr)
	}
	return cortexFileCreated, nil
}

func cortexWriteAll(write func([]byte) (int, error), data []byte) error {
	for len(data) > 0 {
		n, err := write(data)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
