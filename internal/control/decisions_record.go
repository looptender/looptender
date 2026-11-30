package control

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

// DecisionsRecordFileName is a loop's reference to its decisions record:
// decisions-record.json in the loop's state directory. The record itself is
// a file the person owns, outside every repository, where the agent writes
// the person's standing decisions. looptender keeps only the reference and
// what lstat says about the file: it never opens, reads, copies or writes
// the record, and never puts its path in a report. Like
// successor-thread.json it is a file of its own, so a build from before it
// neither reads nor rewrites it, and no other record's format changes.
const DecisionsRecordFileName = "decisions-record.json"

const decisionsRecordFileLimit = 8 << 10

// maxDecisionsRecordPath bounds the referenced path, as goal references are.
const maxDecisionsRecordPath = 2048

// DecisionsRecordStamp is what lstat said about the record: never its content.
type DecisionsRecordStamp struct {
	ModTime time.Time `json:"modTime"`
	Size    int64     `json:"size"`
}

// DecisionsRecord is the reference. By is "person", "supervised session",
// "setup", or the BB thread that named it. Baseline is the record's stamp
// when it was named, so "unchanged since it was named" needs no content.
type DecisionsRecord struct {
	Version  int                  `json:"version"`
	Path     string               `json:"path"`
	By       string               `json:"by"`
	NamedAt  time.Time            `json:"namedAt"`
	Baseline DecisionsRecordStamp `json:"baseline"`
}

// ErrDecisionsRecordUnreadable is a reference that exists and cannot be read.
var ErrDecisionsRecordUnreadable = errors.New("decisions-record.json could not be read")

// LoadDecisionsRecord reads the reference: nil with no error when there is none.
func LoadDecisionsRecord(stateDir string) (*DecisionsRecord, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, DecisionsRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrDecisionsRecordUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, decisionsRecordFileLimit+1))
	var r DecisionsRecord
	if err != nil || len(b) > decisionsRecordFileLimit || json.Unmarshal(b, &r) != nil || r.Version != 1 || !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() || r.Baseline.Size < 0 {
		return nil, ErrDecisionsRecordUnreadable
	}
	return &r, nil
}

// SaveDecisionsRecord replaces the reference.
func SaveDecisionsRecord(stateDir string, r DecisionsRecord) error {
	if !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() {
		return errors.New("invalid decisions record reference")
	}
	r.Version = 1
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, DecisionsRecordFileName), append(b, '\n'), 0o600)
}

// ClearDecisionsRecord removes the reference, never the record; none is not an error.
func ClearDecisionsRecord(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, DecisionsRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func validDecisionsRecordPath(p string) bool {
	return p != "" && len(p) <= maxDecisionsRecordPath && filepath.IsAbs(p) && filepath.Clean(p) == p
}

// States of a decisions record, as an observation finds it.
const (
	DecisionsRecordPresent     = "present"
	DecisionsRecordMissing     = "missing"
	DecisionsRecordUnsupported = "unsupported"
	DecisionsRecordUnavailable = "unavailable"
)

// DecisionsRecordObservation is what one lstat of the record found. Reason
// explains unsupported and unavailable without naming the path.
type DecisionsRecordObservation struct {
	State  string
	Stamp  DecisionsRecordStamp
	Reason string
}

// Lstat and the worktree probe are the only file-system calls an observation
// makes. They are variables so a test can prove nothing else is called:
// there is deliberately no open.
var (
	decisionsLstat = os.Lstat
)

// ObserveDecisionsRecord lstats the record and its parent directories for a
// Git worktree. It never opens the record or follows a symbolic link to it.
func ObserveDecisionsRecord(path string) DecisionsRecordObservation {
	if !validDecisionsRecordPath(path) {
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "the reference is not an absolute, clean path"}
	}
	info, err := decisionsLstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return DecisionsRecordObservation{State: DecisionsRecordMissing}
	case err != nil:
		return DecisionsRecordObservation{State: DecisionsRecordUnavailable, Reason: "the file could not be examined"}
	case info.Mode()&fs.ModeSymlink != 0:
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "it is a symbolic link"}
	case !info.Mode().IsRegular():
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "it is not a regular file"}
	}
	if insideWorktree(filepath.Dir(path)) {
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "it is inside a Git worktree, which could publish it"}
	}
	return DecisionsRecordObservation{State: DecisionsRecordPresent, Stamp: DecisionsRecordStamp{ModTime: info.ModTime().UTC(), Size: info.Size()}}
}

// DecisionsRecordInsideWorktree says whether dir or a parent holds a .git
// entry (a repository's directory, or a linked worktree's file). Only the
// entry's existence is checked; nothing in it is read.
func DecisionsRecordInsideWorktree(dir string) bool { return insideWorktree(dir) }

func insideWorktree(dir string) bool {
	for i := 0; i < 256; i++ {
		if _, err := decisionsLstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	return true // deeper than any real path: treat as unsupported
}

// Unchanged says whether a present record still has the stamp it had when
// it was named: same modification time and size. A content change that
// keeps both is not detected; that is the limit of never reading it.
func (r DecisionsRecord) Unchanged(o DecisionsRecordObservation) bool {
	return o.State == DecisionsRecordPresent && o.Stamp.Size == r.Baseline.Size && o.Stamp.ModTime.Equal(r.Baseline.ModTime)
}
