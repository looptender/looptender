//go:build !windows

package main

import (
	"io/fs"
	"os"
)

func dockPRObservedInfo(_ string, d fs.DirEntry) (os.FileInfo, error) { return d.Info() }
