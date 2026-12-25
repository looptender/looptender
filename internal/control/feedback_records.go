package control

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

const FeedbackRecordsFileName = "feedback-records.json"

var ErrFeedbackRecordsUnreadable = errors.New("feedback-records.json could not be read")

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

func ClearFeedbackRecords(stateDir string) error {
	err := snapshot.Remove(filepath.Join(stateDir, FeedbackRecordsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
