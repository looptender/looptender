//go:build unix

package main

import "syscall"

const awayOpenFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
