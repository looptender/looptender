//go:build unix

package main

import "syscall"

const studioNoFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
