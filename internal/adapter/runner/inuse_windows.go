package runner

import (
	"errors"
	"syscall"
)

func openElsewhere(err error) bool { return errors.Is(err, syscall.Errno(32)) }
