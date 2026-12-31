//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"syscall"
)

func fileIdentity(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d:%s", s.Dev, s.Ino, createdAt(path, s))
}
