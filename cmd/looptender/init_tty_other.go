//go:build !darwin && !linux

package main

import "os"

func ttyPendingInput(*os.File) int { return 0 }

func ttyFlushInput(*os.File) {}
