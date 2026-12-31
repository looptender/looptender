//go:build unix

package lock

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const controlOpenFlags = syscall.O_NONBLOCK

func moveControlUnlessFile(root *os.Root, from, to string) error { return root.Rename(from, to) }

func oneControlMover(root *os.Root) (func(), error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	for range controlTries {
		if err = lockFile(dir); !errors.Is(err, ErrHeld) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		dir.Close()
		return nil, err
	}
	return func() { dir.Close() }, nil
}
