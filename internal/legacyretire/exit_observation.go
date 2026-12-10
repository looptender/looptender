//go:build darwin || linux

package legacyretire

import (
	"context"
	"errors"
	"sync"
	"time"
)

type ExitObservation interface {
	WaitExit(context.Context) (bool, error)
	Close() error
}

type exitObservation struct {
	mu       sync.Mutex
	poll     func(time.Duration) int
	release  func() error
	terminal bool
}

func (o *exitObservation) closeLocked() error {
	if o.terminal {
		return nil
	}
	o.terminal = true
	return o.release()
}
func (o *exitObservation) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.closeLocked()
}

func (o *exitObservation) WaitExit(ctx context.Context) (dead bool, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.terminal {
		return false, ErrUnavailable
	}
	defer func() {
		if e := o.closeLocked(); e != nil {
			dead = false
			err = errors.Join(err, e)
		}
	}()
	deadline, ok := ctx.Deadline()
	if !ok {
		return false, ErrUnavailable
	}
	for {
		if e := ctx.Err(); e != nil {
			return false, e
		}
		wait := time.Until(deadline)
		if wait <= 0 {
			return false, context.DeadlineExceeded
		}
		if wait > 50*time.Millisecond {
			wait = 50 * time.Millisecond
		}
		switch o.poll(wait) {
		case 0:
			continue
		case 1:
			if e := ctx.Err(); e != nil {
				return false, e
			}
			return true, nil
		default:
			return false, ErrUnavailable
		}
	}
}
