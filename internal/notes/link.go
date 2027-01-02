package notes

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	LinkFile     = "note.json"
	maxLinkBytes = 256 << 10
)

var (
	ErrLinkExists  = errors.New("this loop already has a note")
	ErrLinkInvalid = errors.New("the loop's note record cannot be read")
)

type Ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type Link struct {
	Version   int       `json:"version"`
	Note      Ref       `json:"note"`
	Title     string    `json:"title"`
	Steps     []Step    `json:"steps"`
	LinkedAt  time.Time `json:"linkedAt"`
	Ticked    []int     `json:"ticked,omitempty"`
	LastLine  string    `json:"lastLine,omitempty"`
	LineCount int       `json:"lineCount,omitempty"`
}

func (l Link) ticked(number int) bool {
	for _, n := range l.Ticked {
		if n == number {
			return true
		}
	}
	return false
}

func LoadLink(stateDir string) (*Link, error) {
	f, err := os.Open(filepath.Join(stateDir, LinkFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxLinkBytes+1))
	if err != nil {
		return nil, err
	}
	var link Link
	if len(raw) > maxLinkBytes || json.Unmarshal(raw, &link) != nil || link.Version != 1 || link.Note.ID == "" || len(link.Steps) == 0 {
		return nil, ErrLinkInvalid
	}
	return &link, nil
}

func saveLink(stateDir string, link Link) error {
	raw, err := json.MarshalIndent(link, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".note-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(stateDir, LinkFile))
}

func CreateLink(stateDir string, note Ref, goal Goal, now time.Time) (Link, error) {
	existing, err := LoadLink(stateDir)
	if err != nil {
		return Link{}, err
	}
	if existing != nil {
		return Link{}, ErrLinkExists
	}
	link := Link{Version: 1, Note: note, Title: goal.Title, Steps: goal.Steps, LinkedAt: now.UTC()}
	return link, saveLink(stateDir, link)
}
