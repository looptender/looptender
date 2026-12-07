//go:build darwin || linux

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/looptender/looptender/internal/cortexrecords"
)

// readCortexDeferrals returns the loop's deferral file, or nil when there is
// none. The file is never followed through a symbolic link.
func readCortexDeferrals(stateDir string) ([]byte, error) {
	p := filepath.Join(stateDir, cortexrecords.DeferralFileName)
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("deferral_file_unreadable")
	}
	f := os.NewFile(uintptr(fd), "cortex-deferrals")
	defer f.Close()
	return readDeferralFile(f)
}

func readDeferralFile(f *os.File) ([]byte, error) {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("deferral_file_unreadable")
	}
	data, err := io.ReadAll(io.LimitReader(f, cortexrecords.MaxDeferralFileBytes+1))
	if err != nil {
		return nil, errors.New("deferral_file_unreadable")
	}
	return data, nil
}

// appendCortexDeferral opens or creates the loop's deferral file (private,
// never through a symbolic link), takes an exclusive lock without waiting,
// reads what is there, and appends the one line next returns for it. The
// line is synced before the lock is released. A refusal from next writes
// nothing. Errors other than next's are fixed codes.
func appendCortexDeferral(stateDir string, next func(existing []byte) ([]byte, error)) error {
	st, err := os.Lstat(stateDir)
	if err != nil || !st.IsDir() {
		return errors.New("state_dir_unavailable")
	}
	p := filepath.Join(stateDir, cortexrecords.DeferralFileName)
	fd, err := unix.Open(p, unix.O_RDWR|unix.O_CREAT|unix.O_APPEND|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return errors.New("deferral_file_unwritable")
	}
	f := os.NewFile(uintptr(fd), "cortex-deferrals")
	defer f.Close()
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return errors.New("file_locked")
	}
	existing, err := readDeferralFile(f)
	if err != nil {
		return err
	}
	line, err := next(existing)
	if err != nil {
		return err
	}
	if n, err := f.Write(line); err != nil || n != len(line) {
		return errors.New("deferral_file_unwritable")
	}
	if f.Sync() != nil {
		return errors.New("deferral_file_unwritable")
	}
	return nil
}
