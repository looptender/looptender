//go:build !darwin && !linux

package main

import "os"

func memoryUID(os.FileInfo) (uint32, bool) { return 0, false }
func memoryCurrentUID() (uint32, bool)     { return 0, false }
