//go:build unix

package main

import (
	"errors"
	"io"
	"os"
	"syscall"
)

const progressBesideSupported = true

func createProgressBeside(path string, text []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(text)
	if closed := f.Close(); err == nil {
		err = closed
	}
	return err
}

func rewriteProgressBeside(path string, owned func(old []byte) bool, text []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || st.Nlink != 1 || info.Size() > progressBesideMaxBytes {
		return errors.New("not a plain file of its own")
	}
	old, err := io.ReadAll(io.LimitReader(f, progressBesideMaxBytes))
	if err != nil {
		return err
	}
	if !owned(old) {
		return errors.New("not a progress file looptender wrote")
	}
	if string(old) == string(text) {
		return nil
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt(text, 0)
	return err
}
