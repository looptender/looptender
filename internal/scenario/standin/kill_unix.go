//go:build unix

package main

import (
	"os"
	"syscall"
	"time"
)

func killParent() {
	parent := os.Getppid()
	if syscall.Kill(parent, syscall.SIGKILL) != nil {
		return
	}
	for deadline := time.Now().Add(10 * time.Second); os.Getppid() == parent && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}
