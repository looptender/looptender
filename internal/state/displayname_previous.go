package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const DisplayNamePreviousName = "display-name-previous.json"

var ErrDisplayNamePrevious = errors.New("previous display name unavailable")

type DisplayNamePrevious struct {
	Version  int       `json:"version"`
	Name     string    `json:"name,omitempty"`
	Source   string    `json:"source,omitempty"`
	At       time.Time `json:"at,omitempty"`
	Absent   bool      `json:"absent,omitempty"`
	Replaced string    `json:"replaced"`
	Renamed  time.Time `json:"renamed"`
}

func validDisplayNameSource(source string) bool {
	return source == DisplayNameSet || source == DisplayNameInherited || AutoDisplayNameSource(source)
}

func validPrevious(p DisplayNamePrevious) bool {
	if p.Version != 1 || p.Renamed.IsZero() || p.Replaced == "" || CleanDisplayName(p.Replaced) != p.Replaced {
		return false
	}
	if p.Absent {
		return p.Name == "" && p.Source == "" && p.At.IsZero()
	}
	return p.Name != "" && CleanDisplayName(p.Name) == p.Name && validDisplayNameSource(p.Source) && !p.At.IsZero()
}

func SaveDisplayNamePrevious(dir string, was *DisplayName, replaced string, now time.Time) error {
	p := DisplayNamePrevious{Version: 1, Absent: was == nil, Replaced: replaced, Renamed: now.UTC()}
	if was != nil {
		p.Name, p.Source, p.At = was.Name, was.Source, was.At.UTC()
	}
	if !validPrevious(p) {
		return ErrDisplayNamePrevious
	}
	b, err := json.Marshal(p)
	if err != nil {
		return ErrDisplayNamePrevious
	}
	return saveAllowance(dir, DisplayNamePreviousName, b)
}

func LoadDisplayNamePrevious(dir string) (*DisplayNamePrevious, error) {
	path := filepath.Join(dir, DisplayNamePreviousName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxThreadTitleBytes {
		return nil, ErrDisplayNamePrevious
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxThreadTitleBytes {
		return nil, ErrDisplayNamePrevious
	}
	var p DisplayNamePrevious
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || !validPrevious(p) {
		return nil, ErrDisplayNamePrevious
	}
	return &p, nil
}

func RestoreDisplayName(dir string, p DisplayNamePrevious) error {
	if !validPrevious(p) {
		return ErrDisplayNamePrevious
	}
	if p.Absent {
		if err := snapshot.Remove(filepath.Join(dir, DisplayNameName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		b, err := json.Marshal(DisplayName{Version: 1, Name: p.Name, Source: p.Source, At: p.At.UTC()})
		if err != nil {
			return ErrDisplayNamePrevious
		}
		if err := saveAllowance(dir, DisplayNameName, b); err != nil {
			return err
		}
	}
	if err := snapshot.Remove(filepath.Join(dir, DisplayNamePreviousName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
