// Package nativelane keeps Looptender's own lanes: a git worktree and a
// headless agent session started for a coordinator loop, recorded with that
// loop as its parent. See docs/design/native-lanes.md.
//
// Records live in <state_dir>/native-lanes/lanes.json, a file of their own
// with its own version, so the loop's state.json format is unchanged and
// older builds never open it. A record holds no prompt text and no output.
//
// Completion is never inferred from a turn ending. Settle reads the turn's
// structured result through the existing headless runner and then the lane's
// own handoff document, checked with the assignment handoff rules.
package nativelane

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

// Version is the lanes.json version this build reads and writes.
const Version = 1

// Limits on what one loop keeps.
const (
	MaxLanes     = 200
	MaxFileBytes = 1 << 20
	MaxPrompt    = 256 << 10
	DirName      = "native-lanes"
	fileName     = "lanes.json"
	lockName     = "lanes"
	handoffName  = "handoff.json"
	promptName   = "prompt.md"
	turnDirName  = "turn"
	worktreeName = "worktree"
)

// Environment variables a lane's session is given.
const (
	EnvHandoff = "LOOPTENDER_LANE_HANDOFF"
	EnvLaneID  = "LOOPTENDER_LANE_ID"
)

// Lane states.
const (
	// Unknown: the record was saved but the turn was not confirmed started.
	// It counts against the caps and is never retried.
	Unknown   = "unknown"
	Running   = "running"
	Settled   = "settled"    // turn ended cleanly and a valid handoff was read
	NoHandoff = "no_handoff" // turn ended cleanly without a valid handoff
	Errored   = "error"      // turn ended with a structured error class
)

// Backends. Only headless is written in this slice.
const BackendHeadless = "headless"

var laneID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidID reports whether id can name a lane.
func ValidID(id string) bool { return laneID.MatchString(id) }

// Lane is one lane's record.
type Lane struct {
	ID             string     `json:"id"`
	Loop           string     `json:"loop"`
	Route          string     `json:"route"`
	Adapter        string     `json:"adapter"`
	Backend        string     `json:"backend"`
	Repo           string     `json:"repo"`
	Base           string     `json:"base"`
	Branch         string     `json:"branch"`
	Worktree       string     `json:"worktree"`
	SpawnedAt      time.Time  `json:"spawnedAt"`
	State          string     `json:"state"`
	Outcome        string     `json:"outcome,omitempty"`
	ErrorClass     string     `json:"errorClass,omitempty"`
	SettledAt      *time.Time `json:"settledAt,omitempty"`
	AnnouncedAt    *time.Time `json:"announcedAt,omitempty"`
	NoticeAttempts int        `json:"noticeAttempts,omitempty"`
}

// Finished reports whether the lane's turn is over and its state final.
func (l Lane) Finished() bool {
	return l.State == Settled || l.State == NoHandoff || l.State == Errored
}

// File is lanes.json.
type File struct {
	Version   int    `json:"version"`
	Enabled   bool   `json:"enabled"`
	MaxActive int    `json:"maxActive"`
	MaxPerDay int    `json:"maxPerDay"`
	Lanes     []Lane `json:"lanes"`
}

// ErrRecord is returned for a lanes.json this build cannot read.
var ErrRecord = errors.New("native lanes: the lanes record is unreadable or from a newer build")

// Dir is the directory that holds a loop's lanes.
func Dir(stateDir string) string { return filepath.Join(stateDir, DirName) }

// LaneDir is one lane's directory.
func LaneDir(stateDir, id string) string { return filepath.Join(Dir(stateDir), id) }

// TurnDir is the headless runner directory of a lane.
func TurnDir(stateDir, id string) string { return filepath.Join(LaneDir(stateDir, id), turnDirName) }

// HandoffPath is where the lane writes its handoff document.
func HandoffPath(stateDir, id string) string {
	return filepath.Join(LaneDir(stateDir, id), handoffName)
}

// Load reads a loop's lanes. A loop without lanes gives an empty record and
// exists false. It never writes.
func Load(stateDir string) (f File, exists bool, err error) {
	p := filepath.Join(Dir(stateDir), fileName)
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return File{Version: Version}, false, nil
	}
	if err != nil {
		return File{}, false, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > MaxFileBytes {
		return File{}, true, ErrRecord
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return File{}, true, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil || f.Version != Version || len(f.Lanes) > MaxLanes {
		return File{}, true, ErrRecord
	}
	seen := map[string]bool{}
	for _, l := range f.Lanes {
		if !ValidID(l.ID) || seen[l.ID] {
			return File{}, true, ErrRecord
		}
		seen[l.ID] = true
	}
	return f, true, nil
}

func save(stateDir string, f File) error {
	f.Version = Version
	if f.Lanes == nil {
		f.Lanes = []Lane{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > MaxFileBytes {
		return ErrRecord
	}
	if err := os.MkdirAll(Dir(stateDir), 0o700); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(Dir(stateDir), fileName), append(b, '\n'), 0o600, true)
}

// lockWait bounds how long a writer waits for another writer.
var lockWait = 5 * time.Second

// update runs fn on the current record under the lanes lock and saves the
// result when fn returns save true.
func update(stateDir string, fn func(*File) (bool, error)) error {
	if err := os.MkdirAll(Dir(stateDir), 0o700); err != nil {
		return err
	}
	var held *lock.Lock
	for deadline := time.Now().Add(lockWait); ; time.Sleep(10 * time.Millisecond) {
		l, err := lock.AcquireNamed(Dir(stateDir), lockName)
		if err == nil {
			held = l
			break
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return fmt.Errorf("native lanes: the lanes record is busy: %w", err)
		}
	}
	defer held.Release()
	f, _, err := Load(stateDir)
	if err != nil {
		return err
	}
	write, err := fn(&f)
	if err != nil || !write {
		return err
	}
	return save(stateDir, f)
}

// Enable records a person's opt-in and both caps. Both caps are required.
func Enable(stateDir string, maxActive, maxPerDay int) error {
	if maxActive < 1 || maxActive > 50 || maxPerDay < 1 || maxPerDay > 500 {
		return errors.New("native lanes: --max-active must be 1-50 and --max-per-day 1-500")
	}
	return update(stateDir, func(f *File) (bool, error) {
		f.Enabled, f.MaxActive, f.MaxPerDay = true, maxActive, maxPerDay
		return true, nil
	})
}

// Disable turns spawning off. Existing lanes are kept and still settled.
func Disable(stateDir string) error {
	return update(stateDir, func(f *File) (bool, error) {
		f.Enabled = false
		return true, nil
	})
}

// Find returns the lane with id.
func (f File) Find(id string) (Lane, bool) {
	for _, l := range f.Lanes {
		if l.ID == id {
			return l, true
		}
	}
	return Lane{}, false
}

// Counts are what status shows.
type Counts struct {
	Running, Settled, Unannounced, Unknown int
}

// Count summarises f.
func (f File) Count() Counts {
	var c Counts
	for _, l := range f.Lanes {
		switch {
		case l.State == Running:
			c.Running++
		case l.State == Unknown:
			c.Unknown++
		case l.Finished():
			c.Settled++
			if l.AnnouncedAt == nil {
				c.Unannounced++
			}
		}
	}
	return c
}
