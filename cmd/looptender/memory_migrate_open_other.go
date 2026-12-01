//go:build !unix

package main

import "os"

func openMigrateNoFollow(path string) (*os.File, error) {
	return os.Open(path)
}
