//go:build unix

package nativelane

import "syscall"

func syscallMkfifo(path string) error { return syscall.Mkfifo(path, 0o600) }
