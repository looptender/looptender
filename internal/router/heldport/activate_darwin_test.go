//go:build darwin

package heldport

import (
	"errors"
	"syscall"
	"testing"
)

func TestActivatingOutsideAJobIsRefused(t *testing.T) {
	if fds, err := activate("Front"); !errors.Is(err, syscall.ESRCH) || fds != nil {
		t.Fatalf("%v %v", fds, err)
	}
}
