// Package schedule keeps Looptender-owned schedules: person-created jobs that
// run a route from the standard route list with a prompt file in a working
// directory. See docs/design/owned-schedules.md.
//
// State lives in its own versioned file, never in a loop's state.json.
package schedule

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/textfile"
	"github.com/looptender/looptender/internal/userdir"
)

// FileVersion is the version of schedules.json this build writes and reads.
const FileVersion = 1

const (
	fileName     = "schedules.json"
	storeLock    = "schedules-store"
	executorLock = "schedules-executor"
	maxFileBytes = 8 << 20
	// HistoryPerSchedule bounds the occurrences kept for one schedule.
	HistoryPerSchedule = 200
	// DirEnv names another directory for schedule state (absolute).
	DirEnv = "LOOPTENDER_SCHEDULES_DIR"
)

// Missed-run policies.
const (
	MissedCoalesce = "coalesce"
	MissedSkip     = "skip"
)

// Occurrence states.
const (
	StateRequested  = "requested" // a run-now waiting for the executor
	StateAdmitted   = "admitted"
	StateRunning    = "running"
	StateSucceeded  = "succeeded"
	StateFailed     = "failed"
	StateHeld       = "held"
	StateUnknown    = "unknown"
	StateMissed     = "missed"
	StateSkipped    = "skipped"
	StateReconciled = "reconciled"
)

// Occurrence kinds.
const (
	KindScheduled = "scheduled"
	KindManual    = "manual"
)

// Schedule is one job definition and its evaluation cursor.
type Schedule struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Route        string    `json:"route"`
	PromptFile   string    `json:"prompt_file"`
	PromptSHA256 string    `json:"prompt_sha256"`
	Workdir      string    `json:"workdir"`
	Trigger      Trigger   `json:"trigger"`
	Missed       string    `json:"missed"`
	Timeout      string    `json:"timeout"`
	Revision     string    `json:"revision"`
	CreatedAt    time.Time `json:"created_at"`
	// EnabledRevision is the revision a person or coordinator enabled; empty
	// while disabled.
	EnabledRevision string    `json:"enabled_revision,omitempty"`
	EnabledAt       time.Time `json:"enabled_at,omitzero"`
	// EvaluatedThrough: slots at or before this instant have been judged.
	EvaluatedThrough time.Time `json:"evaluated_through,omitzero"`
}

// Enabled reports whether future fires are on.
func (s Schedule) Enabled() bool { return s.EnabledRevision != "" }

// Occurrence is one fire, scheduled or manual, and its single attempt.
type Occurrence struct {
	ID       string    `json:"id"`
	Schedule string    `json:"schedule"`
	Kind     string    `json:"kind"`
	Slot     time.Time `json:"slot,omitzero"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	// Count is how many slots a summary record stands for (missed ranges).
	Count int `json:"count,omitempty"`
	// FiredAs points a missed slot at the occurrence that ran in its place.
	FiredAs  string    `json:"fired_as,omitempty"`
	Revision string    `json:"revision,omitempty"`
	Recorded time.Time `json:"recorded"`
	Attempt  string    `json:"attempt,omitempty"`
	Started  time.Time `json:"started,omitzero"`
	Ended    time.Time `json:"ended,omitzero"`
	PID      int       `json:"pid,omitempty"`
	ExitCode *int      `json:"exit_code,omitempty"`
	Class    string    `json:"error_class,omitempty"`
	// Reconciliation by a person, for unknown and held occurrences.
	PriorState        string    `json:"prior_state,omitempty"`
	ReconciledOutcome string    `json:"reconciled_outcome,omitempty"`
	ReconciledAt      time.Time `json:"reconciled_at,omitzero"`
}

// Active reports an occurrence the executor still owes an outcome for.
func (o Occurrence) Active() bool {
	return o.State == StateRequested || o.State == StateAdmitted || o.State == StateRunning
}

// Holding reports an occurrence that holds its schedule until reconciled.
func (o Occurrence) Holding() bool { return o.State == StateUnknown || o.State == StateHeld }

// File is schedules.json.
type File struct {
	Version     int          `json:"version"`
	LastPass    time.Time    `json:"last_pass,omitzero"`
	Schedules   []Schedule   `json:"schedules"`
	Occurrences []Occurrence `json:"occurrences"`
}

// Find returns the schedule with id.
func (f *File) Find(id string) (*Schedule, bool) {
	for i := range f.Schedules {
		if f.Schedules[i].ID == id {
			return &f.Schedules[i], true
		}
	}
	return nil, false
}

// Occurrence returns the occurrence with id.
func (f *File) Occurrence(id string) (*Occurrence, bool) {
	for i := range f.Occurrences {
		if f.Occurrences[i].ID == id {
			return &f.Occurrences[i], true
		}
	}
	return nil, false
}

// History returns a schedule's occurrences, newest first.
func (f *File) History(id string) []Occurrence {
	var out []Occurrence
	for i := len(f.Occurrences) - 1; i >= 0; i-- {
		if f.Occurrences[i].Schedule == id {
			out = append(out, f.Occurrences[i])
		}
	}
	return out
}

// Hold returns the occurrence holding a schedule, if any.
func (f *File) Hold(id string) (Occurrence, bool) {
	for _, o := range f.Occurrences {
		if o.Schedule == id && o.Holding() {
			return o, true
		}
	}
	return Occurrence{}, false
}

// ActiveFor returns a schedule's occurrence the executor still owes an
// outcome for, if any.
func (f *File) ActiveFor(id string) (Occurrence, bool) {
	for _, o := range f.Occurrences {
		if o.Schedule == id && o.Active() {
			return o, true
		}
	}
	return Occurrence{}, false
}

// record appends an occurrence; an ID already recorded is never recorded
// again.
func (f *File) record(o Occurrence) bool {
	if _, ok := f.Occurrence(o.ID); ok {
		return false
	}
	f.Occurrences = append(f.Occurrences, o)
	return true
}

// prune keeps at most HistoryPerSchedule occurrences per schedule, dropping
// the oldest settled ones. Active and holding occurrences are always kept.
func (f *File) prune() {
	count := map[string]int{}
	for _, o := range f.Occurrences {
		count[o.Schedule]++
	}
	kept := f.Occurrences[:0]
	for _, o := range f.Occurrences {
		if count[o.Schedule] > HistoryPerSchedule && !o.Active() && !o.Holding() {
			count[o.Schedule]--
			continue
		}
		kept = append(kept, o)
	}
	f.Occurrences = kept
}

// Dir is the schedule state directory: $LOOPTENDER_SCHEDULES_DIR, or
// schedules/ in the user state directory.
func Dir() (string, error) {
	if d := os.Getenv(DirEnv); d != "" {
		if !filepath.IsAbs(d) {
			return "", fmt.Errorf("%s must be an absolute path", DirEnv)
		}
		return d, nil
	}
	return userdir.State("schedules")
}

// Store is the schedule state in one directory.
type Store struct{ Dir string }

// Path is the state file.
func (s Store) Path() string { return filepath.Join(s.Dir, fileName) }

// Load reads the file. A missing file is an empty store.
func (s Store) Load() (*File, error) {
	raw, _, err := textfile.ReadRegularNoFollow(s.Path(), maxFileBytes)
	if errors.Is(err, textfile.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
		return &File{Version: FileVersion}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", fileName, err)
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s is not valid: %w", fileName, err)
	}
	if f.Version != FileVersion {
		return nil, fmt.Errorf("%s is version %d; this build reads version %d", fileName, f.Version, FileVersion)
	}
	return &f, nil
}

func (s Store) save(f *File) error {
	f.prune()
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return control.WritePrivateFile(s.Path(), append(raw, '\n'))
}

// lockWait bounds how long a change waits for another change to finish.
const lockWait = 10 * time.Second

func acquireWaiting(dir, name string) (*lock.Lock, error) {
	deadline := time.Now().Add(lockWait)
	for {
		l, err := lock.AcquireNamed(dir, name)
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return l, err
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Update runs change on the current file under the store lock and saves the
// result when change returns nil. The file is written and flushed before
// Update returns.
func (s Store) Update(change func(*File) error) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	l, err := acquireWaiting(s.Dir, storeLock)
	if err != nil {
		return fmt.Errorf("schedule store is busy: %w", err)
	}
	defer l.Release()
	f, err := s.Load()
	if err != nil {
		return err
	}
	if err := change(f); err != nil {
		return err
	}
	return s.save(f)
}

// NewID returns a fresh schedule ID.
func NewID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "sch_" + hex.EncodeToString(b), nil
}

func slotID(id string, slot time.Time) string {
	return id + "@" + slot.UTC().Format("20060102T1504Z")
}

func manualID(id, key string) string { return id + "@manual-" + key }
