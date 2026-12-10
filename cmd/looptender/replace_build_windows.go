//go:build windows

package main

import "os"

func fileOwnedByUser(os.FileInfo) bool { return false }
