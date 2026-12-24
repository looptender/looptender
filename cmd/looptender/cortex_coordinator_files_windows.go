//go:build windows

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
)

func cortexWindowsDir(path string) (os.FileInfo, error) {
	info, err := snapshot.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is not a directory", filepath.Base(path))
	}
	if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
		return nil, errCortexNestedCheckout
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return info, nil
}

func cortexWindowsNoLinkOnPath(path string) error {
	volume := filepath.VolumeName(path)
	dir := volume + string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(path[len(volume):], string(filepath.Separator)), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 || info.Mode()&fs.ModeIrregular != 0 {
			return fmt.Errorf("%s on the memory directory's path is not a plain folder", part)
		}
	}
	return nil
}

func writeCortexFilesPinned(memDir, subName string, bodies [][2]string, record func(name, outcome string)) error {
	if err := cortexWindowsNoLinkOnPath(memDir); err != nil {
		return err
	}
	memInfo, err := cortexWindowsDir(memDir)
	if err != nil {
		return err
	}
	sub := filepath.Join(memDir, subName)
	if err := os.Mkdir(sub, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	subInfo, err := cortexWindowsDir(sub)
	if err != nil {
		return err
	}
	for _, b := range bodies {
		inSub, base := cortexFileParts(b[0])
		dir, want := memDir, memInfo
		if inSub {
			dir, want = sub, subInfo
		}
		outcome, err := createCortexFileChecked(dir, want, base, b[1])
		if err != nil {
			return fmt.Errorf("%s: %w", b[0], err)
		}
		record(b[0], outcome)
	}
	return nil
}

func createCortexFileChecked(dir string, want os.FileInfo, name, body string) (string, error) {
	if before, err := os.Lstat(dir); err != nil || !os.SameFile(want, before) {
		return "", errors.New("the folder changed before the file was created")
	}
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return cortexFileKept, nil
	}
	if err != nil {
		return "", err
	}
	made, statErr := f.Stat()
	at, atErr := os.Lstat(path)
	if atErr != nil || statErr != nil || !os.SameFile(made, at) {
		f.Close()
		return "", errors.New("the file created is not the one at its path; nothing was written to it")
	}
	if now, err := os.Lstat(dir); err != nil || !os.SameFile(want, now) {
		f.Close()
		if after, err := os.Lstat(path); statErr == nil && err == nil && os.SameFile(made, after) {
			os.Remove(path)
		}
		return "", errors.New("the folder changed while the file was created")
	}
	_, werr := f.WriteString(body)
	cerr := f.Close()
	now, derr := os.Lstat(dir)
	if werr == nil && cerr == nil && statErr == nil && derr == nil && os.SameFile(want, now) {
		return cortexFileCreated, nil
	}
	if after, err := os.Lstat(path); statErr == nil && err == nil && os.SameFile(made, after) {
		os.Remove(path)
	}
	return "", errors.Join(errors.New("the folder changed while the file was written"), werr, cerr, derr)
}
