//go:build unix

package workcheckpoint

import "syscall"

const openNoFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
