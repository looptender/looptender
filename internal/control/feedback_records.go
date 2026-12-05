package control

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

// FeedbackRecordsFileName is a loop's reference to its feedback records
// file: feedback-records.json in the loop's state directory. The file is a
// Cortex Markdown file the person owns, outside every repository, where the
// agent appends feedback records (observations, proposals, evaluations,
// dispositions). It has the decisions record's shape, path checks and
// observation (DecisionsRecord, ObserveDecisionsRecord): looptender keeps
// only the reference and what lstat says about the file, and never opens,
// reads, parses, copies or writes it. It is a file of its own, so a build
// from before it neither reads nor rewrites it, and no other record's format
// changes.
const FeedbackRecordsFileName = "feedback-records.json"

// ErrFeedbackRecordsUnreadable is a reference that exists and cannot be read.
var ErrFeedbackRecordsUnreadable = errors.New("feedback-records.json could not be read")

// LoadFeedbackRecords reads the reference: nil with no error when there is none.
func LoadFeedbackRecords(stateDir string) (*DecisionsRecord, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, FeedbackRecordsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrFeedbackRecordsUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, decisionsRecordFileLimit+1))
	var r DecisionsRecord
	if err != nil || len(b) > decisionsRecordFileLimit || json.Unmarshal(b, &r) != nil || r.Version != 1 || !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() || r.Baseline.Size < 0 {
		return nil, ErrFeedbackRecordsUnreadable
	}
	return &r, nil
}

// SaveFeedbackRecords replaces the reference.
func SaveFeedbackRecords(stateDir string, r DecisionsRecord) error {
	if !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() {
		return errors.New("invalid feedback records reference")
	}
	r.Version = 1
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, FeedbackRecordsFileName), append(b, '\n'), 0o600)
}

// ClearFeedbackRecords removes the reference, never the record; none is not an error.
func ClearFeedbackRecords(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, FeedbackRecordsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
