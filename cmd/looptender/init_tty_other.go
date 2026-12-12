//go:build !darwin && !linux

package main

import "os"

func ttyPendingInput(f *os.File) (int, bool) { return ttyPendingUnsupported(f) }

func ttyFlushInput(f *os.File) bool { return ttyFlushUnsupported(f) }
