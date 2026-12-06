package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

// A supervisor start refused because the caller may not supervise the loop
// (another BB thread owns it, a transfer is pending, the loop is
// superseded) used to say so on stderr only, which a background start, a
// service or a script throws away. It is now recorded where a person looks:
// runs.jsonl and a small record that status and doctor show until a
// supervisor starts or a check is recorded. Neither changes control: a
// caller that is refused may not change the loop, only say that it tried.
// The record holds a fixed reason code, never an error's text, so no
// thread ID enters it.

const startRefusalName = "supervisor-start-refused.json"

// startRefusalLogEvery is how often a refusal that repeats with the same
// reason (a service restarting into it) is added to runs.jsonl again.
const startRefusalLogEvery = time.Hour

// Reason codes of a refused supervisor start.
const (
	refusedOwner      = "owned_by_another_thread"
	refusedTransfer   = "transfer_pending"
	refusedSuperseded = "superseded"
	refusedOther      = "not_permitted"
	// stoppedOwnerMoved is not a refused start: a running daemon stopped
	// because the loop's ownership moved to a BB thread it does not belong
	// to. It is kept in the same record, so it is shown, and cleared, the
	// same way: until a supervisor starts or a check is recorded.
	stoppedOwnerMoved = "ownership_moved"
	// Refused only as a service (service_refusal.go): a directory the
	// daemon must write cannot be written, or the configuration names
	// another state directory than the service was installed for.
	refusedUnwritable      = "not_writable"
	refusedStateDirChanged = "state_dir_changed"
)

// modeStopped is startRefusal.Mode for a running daemon that stopped.
const modeStopped = "running"

var refusalText = map[string]string{
	refusedOwner:           "another BB thread owns the loop",
	refusedTransfer:        "a BB transfer of the loop is pending",
	refusedSuperseded:      "the loop is superseded by another",
	refusedOther:           "the loop's ownership or transfer record did not permit it",
	stoppedOwnerMoved:      "the loop's ownership moved to a BB thread this supervisor was not started for",
	refusedUnwritable:      "it cannot write a directory the daemon must write",
	refusedStateDirChanged: "the configuration names another state directory than the service was installed for",
}

type startRefusal struct {
	Version int `json:"version"`
	// At is the first refusal with this reason, Last the latest, Count how
	// many there have been since At.
	At    time.Time `json:"at"`
	Last  time.Time `json:"last"`
	Count int       `json:"count"`
	// Logged is when runs.jsonl last got a line for it.
	Logged time.Time `json:"logged"`
	// Mode is how the supervisor was being started: start, daemon or
	// service.
	Mode   string `json:"mode"`
	Reason string `json:"reason"`
	// CallerThread says whether the refused start had a BB_THREAD_ID: set
	// or unset. The value itself is not recorded.
	CallerThread string `json:"callerThread"`
	// Place is, for not_writable, what the daemon keeps in the directory
	// it could not write, in fixed words (start_writable.go); never a path.
	Place string `json:"place,omitempty"`
	// ServiceStopped says the service exited without asking its manager
	// to restart it, because a restart would be refused the same way
	// (service_refusal.go). Nothing restarts it until a person does.
	ServiceStopped bool `json:"serviceStopped,omitempty"`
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

// refusedStart records a refused supervisor start, then reports it as
// ownershipError does. A held lock (a check or a daemon running) and a
// cancelled start are not refusals and are not recorded.
//
// A service refused for a reason a restart cannot change stops instead of
// failing, so its manager does not restart it into the same refusal
// (service_refusal.go).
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

// noteRefusal records r (its mode, reason, place and whether the service
// stopped), counting it on from an earlier record with the same reason.
// A service that stopped also records it outside the state directory when
// it cannot be written there, since status must still show it.
func noteRefusal(stateDir, loop string, r startRefusal, now time.Time) {
	info, err := os.Stat(stateDir)
	present := err == nil && info.IsDir()
	if !present && !r.ServiceStopped {
		return // never create a loop's state directory for a refusal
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

// noteOwnershipStop records that a running daemon stopped because the
// loop's ownership moved away from it. The daemon's own "stopped" event in
// runs.jsonl carries the cause; this record is what status and the panel
// show until a supervisor starts again.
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

// refusalFallbackDir is where a stopped service's refusal is recorded when
// the loop's state directory cannot hold it: the user's own state
// directory, one file per loop state directory. Tests replace it.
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

// clearStartRefused removes the record once a supervisor has started.
func clearStartRefused(stateDir string) {
	_ = snapshot.Remove(filepath.Join(stateDir, startRefusalName))
	removeRefusalFallback(stateDir)
}

// loadStartRefusal reads the record in the state directory or, failing
// that, a stopped service's record kept outside it.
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
	b, err := os.ReadFile(path)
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

// currentStartRefusal is the refusal to show, or nil: none is shown while a
// daemon answers, or once a check has been recorded after it, since
// something is supervising the loop then. (The check itself removes it;
// this read writes nothing.)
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

// ownershipStop reports whether the record is a running daemon that stopped
// because the loop's owner changed, not a refused start.
func (r *startRefusal) ownershipStop() bool {
	return r != nil && r.Mode == modeStopped && r.Reason == stoppedOwnerMoved
}

// ownershipStopFix is what a person does about it, in fixed words.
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
