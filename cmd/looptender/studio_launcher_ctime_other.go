//go:build !darwin

package main

import "os"

func studioFileChangeTime(os.FileInfo) int64 {
	return 0
}
