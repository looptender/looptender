//go:build unix

package main

import (
	"fmt"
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
		return fmt.Errorf("refusing non-directory or symbolic link: %s", dir)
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
		return fmt.Errorf("directory changed during chmod: %s", dir)
	}
	return f.Chmod(mode)
}
