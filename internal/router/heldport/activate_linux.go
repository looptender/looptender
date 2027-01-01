//go:build linux

package heldport

import (
	"errors"
	"os"
	"strconv"
)

const firstHandedOver = 3

func activate(string) ([]int, error) {
	pid, count := os.Getenv("LISTEN_PID"), os.Getenv("LISTEN_FDS")
	for _, name := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES", "LISTEN_PIDFDID"} {
		os.Unsetenv(name)
	}
	n, err := strconv.Atoi(count)
	if pid != strconv.Itoa(os.Getpid()) || err != nil || n < 0 || n > 64 {
		return nil, errors.New("no socket is named for this process")
	}
	fds := make([]int, n)
	for i := range fds {
		fds[i] = firstHandedOver + i
	}
	return fds, nil
}
