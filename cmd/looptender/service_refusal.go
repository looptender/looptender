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

const modeArmedService = "armed service"

func serviceRefusalLasts(reason string) bool {
	switch reason {
	case refusedOwner, refusedTransfer, refusedSuperseded, refusedUnwritable, refusedStateDirChanged, refusedConfigLocation:
		return true
	}
	return false
}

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

func unwritableRefused(e env, stateDir, loop, mode string, err error) int {
	e.errf("%s refused, nothing changed: %v.", mode, err)
	if mode != "service" || !writeDeniedForGood(err) {
		return exitFailed
	}
	var nw *errNotWritable
	errors.As(err, &nw)
	return stopRefusedService(e, stateDir, loop, startRefusal{Mode: mode, Reason: refusedUnwritable, Place: nw.place.role})
}

func stopRefusedService(e env, stateDir, loop string, r startRefusal) int {
	r.ServiceStopped = true
	noteRefusal(stateDir, loop, r, time.Now())
	e.errf("service: stopped, so its manager does not restart it into the same refusal; `looptender status` says what to do")
	return exitOK
}

func (r *startRefusal) serviceSentence() string {
	return r.serviceSummary() + ". " + r.serviceFix()
}

func (r *startRefusal) serviceSummary() string {
	times := ""
	if r.Count > 1 {
		times = fmt.Sprintf(" (%d times since %s)", r.Count, r.At.Format(time.RFC3339))
	}
	return fmt.Sprintf("the service was refused at %s%s: %s. It stopped so its manager does not restart it every 30s, and nothing supervises the loop until it is started again", r.Last.Format(time.RFC3339), times, r.serviceWhy())
}

func (r *startRefusal) serviceWhy() string {
	if r.Reason == refusedUnwritable && r.Place != "" {
		return "it cannot write the directory where the daemon keeps " + r.Place
	}
	return refusalText[r.Reason]
}

const reinstallService = "`looptender service remove`, then `looptender service install`"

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
	case refusedConfigLocation:
		return "Run `looptender doctor`, which gives the command that moves it, then " + reinstallService + " with the new file."
	case refusedStateDirChanged:
		return "Remove the service for the directory it was installed for (`looptender service remove --state-dir <that directory>`), then `looptender service install`."
	}
	return "Fix the cause, then " + reinstallService + "."
}

func clearServiceStopped(stateDir string) {
	if r := readRefusal(filepath.Join(stateDir, startRefusalName)); r != nil && r.ServiceStopped {
		_ = snapshot.Remove(filepath.Join(stateDir, startRefusalName))
	}
	removeRefusalFallback(stateDir)
}
