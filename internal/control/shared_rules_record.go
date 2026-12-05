package control

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

// SharedRulesRecordFileName is a loop's reference to a shared rules record:
// shared-rules-record.json in the loop's state directory. The record is a
// file the person owns, outside every repository, holding rules that apply
// to every project. It has the same shape, the same path checks and the same
// observation as the decisions record (DecisionsRecord,
// ObserveDecisionsRecord): looptender keeps only the reference and what lstat
// says about the file, and never opens, reads, copies or writes the record.
// It is a file of its own, so a build from before it neither reads nor
// rewrites it, and no other record's format changes.
const SharedRulesRecordFileName = "shared-rules-record.json"

// ErrSharedRulesRecordUnreadable is a reference that exists and cannot be read.
var ErrSharedRulesRecordUnreadable = errors.New("shared-rules-record.json could not be read")

// LoadSharedRulesRecord reads the reference: nil with no error when there is none.
func LoadSharedRulesRecord(stateDir string) (*DecisionsRecord, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, SharedRulesRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrSharedRulesRecordUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, decisionsRecordFileLimit+1))
	var r DecisionsRecord
	if err != nil || len(b) > decisionsRecordFileLimit || json.Unmarshal(b, &r) != nil || r.Version != 1 || !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() || r.Baseline.Size < 0 {
		return nil, ErrSharedRulesRecordUnreadable
	}
	return &r, nil
}

// SaveSharedRulesRecord replaces the reference.
func SaveSharedRulesRecord(stateDir string, r DecisionsRecord) error {
	if !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() {
		return errors.New("invalid shared rules record reference")
	}
	r.Version = 1
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, SharedRulesRecordFileName), append(b, '\n'), 0o600)
}

// ClearSharedRulesRecord removes the reference, never the record; none is not an error.
func ClearSharedRulesRecord(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, SharedRulesRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
