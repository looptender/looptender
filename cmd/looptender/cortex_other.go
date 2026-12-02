//go:build !unix

package main

import (
	"errors"
	"os"
)

func cortexSymlinksSupported() bool {
	return false
}

func cortexCreateSymlink(_, _ string) error {
	return errors.New("symbolic link linking is unsupported on this platform")
}

func cortexChmodDirNoFollow(_ string, _ os.FileMode) error {
	return nil
}
