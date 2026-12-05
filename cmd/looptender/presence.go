package main

import (
	"context"
	"errors"

	"github.com/looptender/looptender/internal/control"
)

// presenceChecker is the operating system's user-presence check (on macOS,
// LocalAuthentication: Touch ID or the login password). Granting a local
// claim authority asks it when it is available: in the dock in addition to
// the person's click, and as the only way to grant from a terminal.
// Removing authority never asks it.
type presenceChecker interface {
	// Available says whether this machine and build can ask at all.
	Available() bool
	// Confirm asks; nil means a person confirmed. reason is shown in the
	// system prompt.
	Confirm(ctx context.Context, reason string) error
}

var errNoPresence = errors.New("user-presence check unavailable")

// noPresence is every platform today. Release builds use CGO_ENABLED=0, so
// LocalAuthentication needs a separately signed helper that is designed but
// not built; until it is, the dock click alone grants and the terminal
// cannot grant.
type noPresence struct{}

func (noPresence) Available() bool                       { return false }
func (noPresence) Confirm(context.Context, string) error { return errNoPresence }

// localPresence is replaced only by tests, with a fake.
var localPresence presenceChecker = noPresence{}

func presenceReason(q control.LocalEnrollRequest) string {
	who := q.Principal
	if who == "" {
		who = "the current owner"
	}
	return "looptender: " + q.Action + " " + who + " as local owner of " + q.Coordinator.Runtime
}
