//go:build !windows

package main

import "os"

func openCortexRegistry(path string) (*os.File, error) {
	return openMigrateNoFollow(path)
}
