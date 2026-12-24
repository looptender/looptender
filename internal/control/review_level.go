package control

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const ReviewLevelFileName = "review-level.json"

type ReviewLevel string

const (
	ReviewLight    ReviewLevel = "light"
	ReviewStandard ReviewLevel = "standard"
	ReviewThorough ReviewLevel = "thorough"
)

func ParseReviewLevel(s string) (ReviewLevel, bool) {
	switch l := ReviewLevel(s); l {
	case ReviewLight, ReviewStandard, ReviewThorough:
		return l, true
	}
	return "", false
}

func (l ReviewLevel) rank() int {
	switch l {
	case ReviewLight:
		return 0
	case ReviewThorough:
		return 2
	}
	return 1
}

func ReviewLevelLowers(from, to ReviewLevel) bool {
	return to.rank() < from.rank()
}

type ReviewLevelRecord struct {
	Version int         `json:"version"`
	Level   ReviewLevel `json:"level"`
	By      string      `json:"by"`
	SetAt   time.Time   `json:"setAt"`
}

var ErrReviewLevelUnreadable = errors.New("review-level.json could not be read")

const reviewLevelFileLimit = 4 << 10

func LoadReviewLevel(stateDir string) (*ReviewLevelRecord, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, ReviewLevelFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrReviewLevelUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, reviewLevelFileLimit+1))
	var r ReviewLevelRecord
	if err != nil || len(b) > reviewLevelFileLimit || json.Unmarshal(b, &r) != nil || r.Version != 1 || r.By == "" || r.SetAt.IsZero() {
		return nil, ErrReviewLevelUnreadable
	}
	if _, ok := ParseReviewLevel(string(r.Level)); !ok {
		return nil, ErrReviewLevelUnreadable
	}
	return &r, nil
}

func SaveReviewLevel(stateDir string, r ReviewLevelRecord) error {
	if _, ok := ParseReviewLevel(string(r.Level)); !ok || r.By == "" || r.SetAt.IsZero() {
		return errors.New("invalid review level record")
	}
	r.Version = 1
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, ReviewLevelFileName), append(b, '\n'), 0o600)
}

func ClearReviewLevel(stateDir string) error {
	err := snapshot.Remove(filepath.Join(stateDir, ReviewLevelFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
