//go:build darwin || linux

package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func writeCortexProposalFiles(dir, sub string, names []string, body func(int) []byte) (written, existing int, err error) {
	if len(names) == 0 {
		return 0, 0, nil
	}
	p := filepath.Join(dir, sub)
	if err := unix.Mkdir(p, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return 0, 0, err
	}
	dfd, err := unix.Open(p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, 0, err
	}
	defer unix.Close(dfd)
	for i, name := range names {
		fd, err := unix.Openat(dfd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if errors.Is(err, unix.EEXIST) {
			existing++
			continue
		}
		if err != nil {
			return written, existing, err
		}
		f := os.NewFile(uintptr(fd), name)
		_, werr := f.Write(body(i))
		cerr := f.Close()
		if werr != nil || cerr != nil {
			unix.Unlinkat(dfd, name, 0)
			return written, existing, errors.New("proposal_write_refused")
		}
		written++
	}
	return written, existing, nil
}
