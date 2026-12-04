// Package sharedpaths implements the bounded, explicit shared changed-path
// diagnostic. It grants no scheduling, repository-writing or merge authority.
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

// Every acquisition uses the enclosing deadline; equality is expired. Filesystem
// calls are cooperative observations, not interruptible hostile-host isolation.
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
