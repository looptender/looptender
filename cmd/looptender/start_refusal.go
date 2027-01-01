package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

const startRefusalName = "supervisor-start-refused.json"

const startRefusalLogEvery = time.Hour

const (
	refusedOwner           = "owned_by_another_thread"
	refusedTransfer        = "transfer_pending"
	refusedSuperseded      = "superseded"
	refusedOther           = "not_permitted"
	stoppedOwnerMoved      = "ownership_moved"
	refusedUnwritable      = "not_writable"
	refusedStateDirChanged = "state_dir_changed"
	refusedConfigLocation  = configLocationReason
)

const modeStopped = "running"

var refusalText = map[string]string{
	refusedOwner:           "another BB thread owns the loop",
	refusedTransfer:        "a BB transfer of the loop is pending",
	refusedSuperseded:      "the loop is superseded by another",
	refusedOther:           "the loop's ownership or transfer record did not permit it",
	stoppedOwnerMoved:      "the loop's ownership moved to a BB thread this supervisor was not started for",
	refusedUnwritable:      "it cannot write a directory the daemon must write",
	refusedStateDirChanged: "the configuration names another state directory than the service was installed for",
	refusedConfigLocation:  "the configuration or a route file is in a folder the loop's sandboxed agent may write",
}

type startRefusal struct {
	Version        int       `json:"version"`
	At             time.Time `json:"at"`
	Last           time.Time `json:"last"`
	Count          int       `json:"count"`
	Logged         time.Time `json:"logged"`
	Mode           string    `json:"mode"`
	Reason         string    `json:"reason"`
	CallerThread   string    `json:"callerThread"`
	Place          string    `json:"place,omitempty"`
	ServiceStopped bool      `json:"serviceStopped,omitempty"`
}

func refusalReason(err error) string {
	switch {
	case errors.Is(err, control.ErrOwnerConflict):
		return refusedOwner
	case errors.Is(err, control.ErrTransferPending):
		return refusedTransfer
	case errors.Is(err, control.ErrSuperseded):
		return refusedSuperseded
	}
	return refusedOther
}

func refusedStart(e env, stateDir, loop, mode string, err error) int {
	if !errors.Is(err, lock.ErrHeld) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		if reason := refusalReason(err); mode == "service" && serviceRefusalLasts(reason) {
			e.errf("ownership: %v", err)
			return stopRefusedService(e, stateDir, loop, startRefusal{Mode: mode, Reason: reason})
		}
		noteStartRefused(stateDir, loop, mode, err, time.Now())
	}
	return ownershipError(e, err)
}

func noteStartRefused(stateDir, loop, mode string, cause error, now time.Time) {
	noteRefusal(stateDir, loop, startRefusal{Mode: mode, Reason: refusalReason(cause)}, now)
}

func noteRefusal(stateDir, loop string, r startRefusal, now time.Time) {
	info, err := os.Stat(stateDir)
	present := err == nil && info.IsDir()
	if !present && !r.ServiceStopped {
		return
	}
	now = now.UTC()
	r.Version, r.At, r.Last, r.Count, r.CallerThread = 1, now, now, 1, callerThreadSet()
	if old := loadStartRefusal(stateDir); old != nil && old.Reason == r.Reason && old.Mode != modeStopped {
		r.At, r.Count, r.Logged = old.At, old.Count+1, old.Logged
	}
	log := r.Logged.IsZero() || now.Sub(r.Logged) >= startRefusalLogEvery
	if log {
		r.Logged = now
	}
	saved := present && saveStartRefusal(stateDir, r) == nil
	if r.ServiceStopped {
		if saved {
			removeRefusalFallback(stateDir)
		} else {
			saveRefusalFallback(stateDir, r)
		}
	}
	if log && present {
		_ = state.Append(stateDir, state.Event{At: now, Loop: loop, Event: "daemon", Reason: "start_refused", Error: r.Reason, Extra: map[string]any{"mode": r.Mode, "callerThread": r.CallerThread, "count": r.Count, "serviceStopped": r.ServiceStopped}})
	}
}

func noteOwnershipStop(stateDir string, now time.Time) {
	if info, err := os.Stat(stateDir); err != nil || !info.IsDir() {
		return
	}
	now = now.UTC()
	saveStartRefusal(stateDir, startRefusal{Version: 1, At: now, Last: now, Count: 1, Logged: now, Mode: modeStopped, Reason: stoppedOwnerMoved, CallerThread: callerThreadSet()})
}

func callerThreadSet() string {
	if os.Getenv("BB_THREAD_ID") != "" {
		return "set"
	}
	return "unset"
}

func saveStartRefusal(stateDir string, r startRefusal) error {
	return writeRefusal(stateDir, filepath.Join(stateDir, startRefusalName), r)
}

func writeRefusal(dir, path string, r startRefusal) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".start-refused-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, werr := f.Write(b)
	if cerr := f.Close(); werr != nil || cerr != nil {
		return errors.Join(werr, cerr)
	}
	return snapshot.Replace(f.Name(), path)
}

var refusalFallbackDir = func() (string, error) { return userdir.State("refused-service-starts") }

func refusalFallbackPath(stateDir string) string {
	dir, err := refusalFallbackDir()
	if err != nil || dir == "" {
		return ""
	}
	if c, err := canonicalFuturePath(stateDir); err == nil {
		stateDir = c
	}
	return filepath.Join(dir, serviceIdentity(stateDir)+".json")
}

func saveRefusalFallback(stateDir string, r startRefusal) {
	if path := refusalFallbackPath(stateDir); path != "" && os.MkdirAll(filepath.Dir(path), 0o700) == nil {
		_ = writeRefusal(filepath.Dir(path), path, r)
	}
}

func removeRefusalFallback(stateDir string) {
	if path := refusalFallbackPath(stateDir); path != "" {
		_ = snapshot.Remove(path)
	}
}

func clearStartRefused(stateDir string) {
	_ = snapshot.Remove(filepath.Join(stateDir, startRefusalName))
	removeRefusalFallback(stateDir)
}

func loadStartRefusal(stateDir string) *startRefusal {
	r := readRefusal(filepath.Join(stateDir, startRefusalName))
	if path := refusalFallbackPath(stateDir); path != "" {
		if f := readRefusal(path); f != nil && f.ServiceStopped && (r == nil || f.Last.After(r.Last)) {
			return f
		}
	}
	return r
}

func readRefusal(path string) *startRefusal {
	b, err := snapshot.ReadRegular(path, config.MaxFileBytes)
	if err != nil {
		return nil
	}
	var r startRefusal
	if json.Unmarshal(b, &r) != nil || r.Version != 1 || r.At.IsZero() || refusalText[r.Reason] == "" {
		return nil
	}
	if r.Last.Before(r.At) {
		r.Last = r.At
	}
	return &r
}

func currentStartRefusal(stateDir string, checkedAt time.Time, d daemonStatus) *startRefusal {
	r := loadStartRefusal(stateDir)
	switch {
	case r == nil:
		return nil
	case !checkedAt.IsZero() && checkedAt.After(r.Last):
		return nil
	case d.State == "responsive":
		return nil
	}
	return r
}

func (r *startRefusal) ownershipStop() bool {
	return r != nil && r.Mode == modeStopped && r.Reason == stoppedOwnerMoved
}

const ownershipStopFix = "No supervisor has started since. Start one from the owning BB thread: looptender start --background"

func (r *startRefusal) sentence() string {
	if r.ServiceStopped {
		return r.serviceSentence()
	}
	if r.ownershipStop() {
		return fmt.Sprintf("the supervisor stopped at %s: %s. %s", r.Last.Format(time.RFC3339), refusalText[r.Reason], ownershipStopFix)
	}
	times := ""
	if r.Count > 1 {
		times = fmt.Sprintf(" (%d times since %s)", r.Count, r.At.Format(time.RFC3339))
	}
	return fmt.Sprintf("the last supervisor start (%s) was refused at %s%s: %s; it ran with BB_THREAD_ID %s. No supervisor has started since", r.Mode, r.Last.Format(time.RFC3339), times, refusalText[r.Reason], r.CallerThread)
}
