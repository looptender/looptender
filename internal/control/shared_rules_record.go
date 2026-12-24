package control

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

const SharedRulesRecordFileName = "shared-rules-record.json"

var ErrSharedRulesRecordUnreadable = errors.New("shared-rules-record.json could not be read")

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

func ClearSharedRulesRecord(stateDir string) error {
	err := snapshot.Remove(filepath.Join(stateDir, SharedRulesRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
