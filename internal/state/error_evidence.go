package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/snapshot"
)

const ErrorEvidenceFileName = "error-evidence.json"

type ErrorEvidenceRecord struct {
	CheckAt time.Time       `json:"checkAt"`
	Detail  evidence.Detail `json:"detail"`
}

func SaveErrorEvidence(dir string, checkAt time.Time, detail *evidence.Detail) error {
	path := filepath.Join(dir, ErrorEvidenceFileName)
	if detail == nil || checkAt.IsZero() {
		if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	rec := ErrorEvidenceRecord{
		CheckAt: checkAt.UTC(),
		Detail:  evidence.Clean(*detail),
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+ErrorEvidenceFileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := snapshot.Sync(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, path)
}

func LoadErrorEvidence(dir string, checkAt time.Time) *evidence.Detail {
	if checkAt.IsZero() {
		return nil
	}
	b, err := snapshot.ReadRecord(filepath.Join(dir, ErrorEvidenceFileName))
	if err != nil || len(b) > 4096 {
		return nil
	}
	var rec ErrorEvidenceRecord
	if json.Unmarshal(b, &rec) != nil || !rec.CheckAt.Equal(checkAt) {
		return nil
	}
	cleaned := evidence.Clean(rec.Detail)
	return &cleaned
}
