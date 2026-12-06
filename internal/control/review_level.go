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

// ReviewLevelFileName is a loop's review level: review-level.json in the
// loop's state directory. The level says how many Low and nit review
// findings the loop's review lanes block a merge on. It is guidance the
// coordinator and its review briefs read; looptender never reads a review,
// never checks a finding and never merges. It is a file of its own, so a
// build from before it neither reads nor rewrites it, and a loop with none
// is at ReviewStandard.
const ReviewLevelFileName = "review-level.json"

// ReviewLevel is light, standard or thorough. Only how Low and nit findings
// are treated differs between them: at every level the independent review,
// green checks on the current head, and every security or privacy finding
// and every finding above Low still block.
type ReviewLevel string

const (
	ReviewLight    ReviewLevel = "light"
	ReviewStandard ReviewLevel = "standard"
	ReviewThorough ReviewLevel = "thorough"
)

// ParseReviewLevel accepts exactly one of the three level names.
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

// ReviewLevelLowers reports whether moving from one level to another lowers
// scrutiny: makes a Low or nit finding that blocked under from no longer
// block under to. An unknown level counts as standard.
func ReviewLevelLowers(from, to ReviewLevel) bool {
	return to.rank() < from.rank()
}

// ReviewLevelRecord is the saved level, who set it and when.
type ReviewLevelRecord struct {
	Version int         `json:"version"`
	Level   ReviewLevel `json:"level"`
	By      string      `json:"by"`
	SetAt   time.Time   `json:"setAt"`
}

// ErrReviewLevelUnreadable is a record that exists and cannot be read.
var ErrReviewLevelUnreadable = errors.New("review-level.json could not be read")

const reviewLevelFileLimit = 4 << 10

// LoadReviewLevel reads the record: nil with no error when there is none.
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

// SaveReviewLevel replaces the record.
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

// ClearReviewLevel removes the record, returning the loop to standard; none
// is not an error.
func ClearReviewLevel(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, ReviewLevelFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
