//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
)

var routerServiceProgram = func() string {
	dir, err := resolveRouterDir("")
	if err != nil {
		return ""
	}
	rec, ok, err := readRouterServiceRecord(dir)
	if err != nil || !ok || rec.Executable == "" {
		return ""
	}
	self, err := os.Executable()
	if err != nil {
		return rec.Executable
	}
	if a, err := filepath.EvalSymlinks(self); err == nil {
		self = a
	}
	b := rec.Executable
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	if filepath.Clean(self) == filepath.Clean(b) {
		return ""
	}
	return rec.Executable
}
