package sharedpaths

import (
	"errors"
	"time"
)

var errUnavailable = errors.New("shared paths unavailable")

const (
	maxConfig    = 64 << 10
	maxIndex     = 16 << 20
	maxOutput    = 1 << 20
	maxStderr    = 64 << 10
	maxPaths     = 4096
	maxPathBytes = 4096
	maxEntries   = 16384
	maxDepth     = 16
	maxNames     = 1 << 20
)

type budget struct {
	end time.Time
	now func() time.Time
}

func (b budget) check() error {
	if b.now == nil || b.end.IsZero() || !b.now().Before(b.end) {
		return errUnavailable
	}
	return nil
}
