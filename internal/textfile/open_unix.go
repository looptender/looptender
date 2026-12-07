//go:build unix

package textfile

import (
	"golang.org/x/sys/unix"
	"os"
)

func openRegular(path string) (inputFile, error) {
	return openUnix(path, unix.Open)
}

func openUnix(path string, acquire func(string, int, uint32) (int, error)) (inputFile, error) {
	return openUnixFlags(path, acquire, 0)
}

func openRegularNoFollow(path string) (inputFile, error) {
	return openUnixFlags(path, unix.Open, unix.O_NOFOLLOW)
}

func openUnixFlags(path string, acquire func(string, int, uint32) (int, error), extra int) (inputFile, error) {
	fd, err := acquire(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|extra, 0)
	if err != nil {
		return nil, acquisitionError(err)
	}
	return os.NewFile(uintptr(fd), path), nil
}
