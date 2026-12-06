package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

// A service's manager restarts a daemon that fails: launchd's KeepAlive
// with SuccessfulExit false, and systemd's Restart=on-failure, both about
// every 30 seconds (service_launchd.go, service_systemd.go). A daemon whose
// start is refused for a reason no restart changes (another BB thread owns
// the loop, a directory it must write is denied to it) used to fail, be
// restarted, fail the same way, and so on, with nothing said where a person
// looks. Such a refusal now exits 0, which neither manager restarts after,
// and is recorded for status, doctor and the panel with what to do about
// it. Installed definitions need no change: both managers already leave a
// daemon that exits 0 stopped, as they do for an archived loop.
//
// Everything else still fails and is restarted: a held daemon lock, a full
// disk, an unreadable configuration, an ownership record that could not be
// read. Those can clear by themselves, and a retry is what they need.

// modeArmedService is a service with an armed entry budget (service_budget.go):
// its budget already bounds and records restarts, and holds once spent, so
// its refusals still fail and are spent against it.
const modeArmedService = "armed service"

// serviceRefusalLasts reports whether a restart would be refused the same
// way until a person changes something.
func serviceRefusalLasts(reason string) bool {
	switch reason {
	case refusedOwner, refusedTransfer, refusedSuperseded, refusedUnwritable, refusedStateDirChanged:
		return true
	}
	return false
}

// writeDeniedForGood reports whether a failed write probe is denied, not
// short of something: permission, a read-only file system, or a file where
// a directory must be. A full disk or quota, or an I/O error, is retried.
// So is a directory that does not exist under a parent it cannot write:
// a volume not mounted yet (a service loaded at login before its disk)
// leaves the probe at a root-owned mount point such as /Volumes, and the
// directory can appear without anything else changing.
func writeDeniedForGood(err error) bool {
	var nw *errNotWritable
	if !errors.As(err, &nw) {
		return false
	}
	if filepath.Clean(nw.dir) != filepath.Clean(nw.place.dir) {
		return false
	}
	return errors.Is(nw.cause, fs.ErrPermission) || errors.Is(nw.cause, syscall.EROFS) || errors.Is(nw.cause, syscall.ENOTDIR) || nw.cause.Error() == errNotADirectory
}

const errNotADirectory = "not a directory"

// unwritableRefused reports a daemon that cannot write where it must. A
// service denied for good stops; anything else fails as before.
func unwritableRefused(e env, stateDir, loop, mode string, err error) int {
	e.errf("%s refused, nothing changed: %v.", mode, err)
	if mode != "service" || !writeDeniedForGood(err) {
		return exitFailed
	}
	var nw *errNotWritable
	errors.As(err, &nw)
	return stopRefusedService(e, stateDir, loop, startRefusal{Mode: mode, Reason: refusedUnwritable, Place: nw.place.role})
}

// stopRefusedService records the refusal and exits so the manager does not
// restart the service.
func stopRefusedService(e env, stateDir, loop string, r startRefusal) int {
	r.ServiceStopped = true
	noteRefusal(stateDir, loop, r, time.Now())
	e.errf("service: stopped, so its manager does not restart it into the same refusal; `looptender status` says what to do")
	return exitOK
}

// serviceSentence is a stopped service's refusal, then what to do, on one
// line.
func (r *startRefusal) serviceSentence() string {
	return r.serviceSummary() + ". " + r.serviceFix()
}

// serviceSummary is serviceSentence without what to do.
func (r *startRefusal) serviceSummary() string {
	times := ""
	if r.Count > 1 {
		times = fmt.Sprintf(" (%d times since %s)", r.Count, r.At.Format(time.RFC3339))
	}
	return fmt.Sprintf("the service was refused at %s%s: %s. It stopped so its manager does not restart it every 30s, and nothing supervises the loop until it is started again", r.Last.Format(time.RFC3339), times, r.serviceWhy())
}

// serviceWhy is why the service was refused, in fixed words.
func (r *startRefusal) serviceWhy() string {
	if r.Reason == refusedUnwritable && r.Place != "" {
		return "it cannot write the directory where the daemon keeps " + r.Place
	}
	return refusalText[r.Reason]
}

// reinstallService is how a person starts a stopped service again.
const reinstallService = "`looptender service remove`, then `looptender service install`"

// serviceFix is what a person does, in fixed words.
func (r *startRefusal) serviceFix() string {
	switch r.Reason {
	case refusedOwner:
		return "A BB thread owns this loop and supervises it from there; remove this loop's service: `looptender service remove`."
	case refusedTransfer:
		return "Finish or cancel the pending BB transfer, then " + reinstallService + "."
	case refusedSuperseded:
		return "Another loop carries this work; remove this loop's service: `looptender service remove`."
	case refusedUnwritable:
		return "Give the service write access to that directory (on macOS, a protected folder such as Documents is a common cause) or move it, then " + reinstallService + "."
	case refusedStateDirChanged:
		return "Remove the service for the directory it was installed for (`looptender service remove --state-dir <that directory>`), then `looptender service install`."
	}
	return "Fix the cause, then " + reinstallService + "."
}

// clearServiceStopped removes a stopped service's refusal for this state
// directory, in it and kept outside it, once its service is removed. A
// refusal of another start is left for status.
func clearServiceStopped(stateDir string) {
	if r := readRefusal(filepath.Join(stateDir, startRefusalName)); r != nil && r.ServiceStopped {
		_ = snapshot.Remove(filepath.Join(stateDir, startRefusalName))
	}
	removeRefusalFallback(stateDir)
}
