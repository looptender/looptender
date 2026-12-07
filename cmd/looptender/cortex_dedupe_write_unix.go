//go:build darwin || linux

package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/looptender/looptender/internal/cortexdedupe"
)

func writeCortexDedupeProposals(dir string, pairs []cortexdedupe.Pair, threshold float64) (written, existing int, err error) {
	if len(pairs) == 0 {
		return 0, 0, nil
	}
	p := filepath.Join(dir, cortexdedupe.ProposalDir)
	if err := unix.Mkdir(p, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return 0, 0, err
	}
	dfd, err := unix.Open(p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, 0, err
	}
	defer unix.Close(dfd)
	for _, pair := range pairs {
		fd, err := unix.Openat(dfd, pair.File, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if errors.Is(err, unix.EEXIST) {
			existing++
			continue
		}
		if err != nil {
			return written, existing, err
		}
		f := os.NewFile(uintptr(fd), pair.File)
		_, werr := f.Write(cortexdedupe.ProposalJSON(pair, threshold))
		cerr := f.Close()
		if werr != nil || cerr != nil {
			unix.Unlinkat(dfd, pair.File, 0)
			return written, existing, errors.New("proposal_write_refused")
		}
		written++
	}
	return written, existing, nil
}
