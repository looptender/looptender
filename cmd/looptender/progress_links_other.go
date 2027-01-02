//go:build !unix

package main

import "os"

func singleLink(os.FileInfo) bool { return true }
