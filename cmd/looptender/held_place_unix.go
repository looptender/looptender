//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"syscall"
	"time"
)

func placeOf(path string) (id string, changed time.Time) {
	info, err := os.Stat(path)
	if err != nil {
		return "", time.Time{}
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", time.Time{}
	}
	return fmt.Sprintf("%d:%d", s.Dev, s.Ino) + madeAt(path), changedAt(s)
}
