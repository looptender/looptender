//go:build unix

package main

import (
	"errors"
	"os"
)

func cortexSymlinksSupported() bool {
	return true
}

func cortexCreateSymlink(target, linkPath string) error {
	return os.Symlink(target, linkPath)
}

func cortexChmodDirNoFollow(dir string, mode os.FileMode) error {
	linfo, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.IsDir() {
		return errors.New("refusing non-directory or symbolic link")
	}
	f, err := openMigrateNoFollow(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil {
		return err
	}
	if !finfo.IsDir() || !os.SameFile(linfo, finfo) {
		return errors.New("directory changed during chmod")
	}
	return f.Chmod(mode)
}
