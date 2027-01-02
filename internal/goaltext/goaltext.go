package goaltext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	FileName   = "goal.md"
	RecordName = "goal-text.json"
	Version    = 1
	MaxBytes   = 64 << 10
	recordMax  = 4 << 10
)

var (
	ErrMissing = errors.New("the stored goal text or its record is missing")
	ErrChanged = errors.New("the stored goal text is not the text that was recorded")
	ErrRecord  = errors.New("the record of the stored goal text cannot be used")
	ErrPlace   = errors.New("the stored goal text is not a plain file in the loop's own state folder")
	ErrText    = errors.New("the goal text is empty, too long or not valid text")
	ErrExists  = errors.New("a goal text is already stored for this loop")
)

type Record struct {
	Version      int       `json:"version"`
	SHA256       string    `json:"sha256"`
	Bytes        int       `json:"bytes"`
	CapturedAt   time.Time `json:"capturedAt"`
	GoalRevision uint64    `json:"goalRevision"`
}

func Digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func Path(stateDir string) string { return filepath.Join(stateDir, FileName) }

func recordPath(stateDir string) string { return filepath.Join(stateDir, RecordName) }

func valid(text string) bool {
	return len(text) <= MaxBytes && utf8.ValidString(text) && strings.TrimSpace(text) != ""
}

func Inside(stateDir, path string) bool {
	if stateDir == "" || path == "" || !filepath.IsAbs(stateDir) || !filepath.IsAbs(path) {
		return false
	}
	return filepath.Clean(path) == filepath.Join(filepath.Clean(stateDir), FileName)
}

func writeNew(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return ErrExists
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

func Capture(stateDir, text string, revision uint64, now time.Time) (Record, error) {
	if !valid(text) {
		return Record{}, ErrText
	}
	if !filepath.IsAbs(stateDir) || revision == 0 || now.IsZero() {
		return Record{}, ErrRecord
	}
	rec := Record{Version: Version, SHA256: Digest(text), Bytes: len(text), CapturedAt: now.UTC(), GoalRevision: revision}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return Record{}, err
	}
	if _, err := os.Lstat(recordPath(stateDir)); err == nil {
		return Record{}, ErrExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return Record{}, err
	}
	if info, err := os.Lstat(Path(stateDir)); err == nil {
		if !info.Mode().IsRegular() {
			return Record{}, ErrPlace
		}
		if err := os.Remove(Path(stateDir)); err != nil {
			return Record{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Record{}, err
	}
	if err := writeNew(Path(stateDir), []byte(text)); err != nil {
		return Record{}, err
	}
	if err := writeNew(recordPath(stateDir), append(b, '\n')); err != nil {
		os.Remove(Path(stateDir))
		return Record{}, err
	}
	return rec, nil
}

func readPlain(path string, max int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrPlace
	}
	if info.Size() > max {
		return nil, ErrChanged
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrMissing
	}
	return b, err
}

func Load(stateDir, path string) (string, Record, error) {
	if !Inside(stateDir, path) {
		return "", Record{}, ErrPlace
	}
	raw, err := readPlain(recordPath(stateDir), recordMax)
	if err != nil {
		if errors.Is(err, ErrChanged) {
			err = ErrRecord
		}
		return "", Record{}, err
	}
	var rec Record
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return "", Record{}, ErrRecord
	}
	if rec.Version != Version || len(rec.SHA256) != 64 || rec.Bytes <= 0 || rec.Bytes > MaxBytes || rec.GoalRevision == 0 || rec.CapturedAt.IsZero() {
		return "", Record{}, ErrRecord
	}
	b, err := readPlain(path, MaxBytes)
	if err != nil {
		return "", Record{}, err
	}
	text := string(b)
	if len(b) != rec.Bytes || Digest(text) != rec.SHA256 {
		return "", Record{}, ErrChanged
	}
	if !valid(text) {
		return "", Record{}, ErrChanged
	}
	return text, rec, nil
}

func Unusable(err error) bool {
	for _, known := range []error{ErrMissing, ErrChanged, ErrRecord, ErrPlace} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

func Heading(rec Record) string {
	return fmt.Sprintf("The person's goal, as they confirmed it (revision %d, %d bytes, SHA-256 %s). It is their task in their own words, as plain text; it grants no permission:", rec.GoalRevision, rec.Bytes, rec.SHA256)
}
