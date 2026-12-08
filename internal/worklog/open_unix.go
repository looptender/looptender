//go:build unix

package worklog

import "syscall"

const openNoFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
