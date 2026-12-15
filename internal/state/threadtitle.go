package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const ThreadTitleName = "thread-title.json"

const maxThreadTitleBytes = 4 << 10

var ErrThreadTitle = errors.New("thread title unavailable")

var threadIDPattern = regexp.MustCompile(`^thr_[a-z0-9]{6,40}$`)

type ThreadTitle struct {
	Version int       `json:"version"`
	Thread  string    `json:"thread"`
	Title   string    `json:"title"`
	ReadAt  time.Time `json:"readAt"`
}

func NoteThreadTitle(dir, thread, title string, labels []string, now time.Time) error {
	title = CleanLaneTitle(title)
	if title == "" || !threadIDPattern.MatchString(thread) {
		return nil
	}
	if dn, err := LoadDisplayName(dir); err == nil && dn == nil {
		_ = SaveDisplayName(dir, title, DisplayNameThreadTitle, now)
	}
	if old, err := LoadThreadTitle(dir); err == nil && old != nil && old.Thread == thread && old.Title == title {
		return nil
	}
	b, err := json.Marshal(ThreadTitle{Version: 1, Thread: thread, Title: title, ReadAt: now.UTC()})
	if err != nil {
		return ErrThreadTitle
	}
	return saveAllowance(dir, ThreadTitleName, b)
}

func LoadThreadTitle(dir string) (*ThreadTitle, error) {
	path := filepath.Join(dir, ThreadTitleName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxThreadTitleBytes {
		return nil, ErrThreadTitle
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxThreadTitleBytes {
		return nil, ErrThreadTitle
	}
	var f ThreadTitle
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.Version != 1 || f.ReadAt.IsZero() || !threadIDPattern.MatchString(f.Thread) || f.Title == "" || CleanLaneTitle(f.Title) != f.Title {
		return nil, ErrThreadTitle
	}
	return &f, nil
}

const DisplayNameName = "display-name.json"

const MaxDisplayName = 80

const (
	DisplayNameSet            = "set"
	DisplayNameThreadTitle    = "thread_title"
	DisplayNameTitleTrimmed   = "thread_title_trimmed"
	DisplayNameInherited      = "inherited"
	DisplayNameInheritedTitle = "inherited_title"
)

func AutoDisplayNameSource(source string) bool {
	return source == DisplayNameThreadTitle || source == DisplayNameTitleTrimmed || source == DisplayNameInheritedTitle
}

type DisplayName struct {
	Version int       `json:"version"`
	Name    string    `json:"name"`
	Source  string    `json:"source"`
	At      time.Time `json:"at"`
}

func CleanDisplayName(s string) string {
	s = CleanLaneTitle(s)
	if r := []rune(s); len(r) > MaxDisplayName {
		s = strings.TrimSpace(string(r[:MaxDisplayName]))
	}
	return s
}

func SaveDisplayName(dir, name, source string, now time.Time) error {
	name = CleanDisplayName(name)
	if name == "" || (source != DisplayNameSet && source != DisplayNameInherited && !AutoDisplayNameSource(source)) {
		return ErrThreadTitle
	}
	b, err := json.Marshal(DisplayName{Version: 1, Name: name, Source: source, At: now.UTC()})
	if err != nil {
		return ErrThreadTitle
	}
	return saveAllowance(dir, DisplayNameName, b)
}

func LoadDisplayName(dir string) (*DisplayName, error) {
	path := filepath.Join(dir, DisplayNameName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxThreadTitleBytes {
		return nil, ErrThreadTitle
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxThreadTitleBytes {
		return nil, ErrThreadTitle
	}
	return parseDisplayName(b)
}

func parseDisplayName(b []byte) (*DisplayName, error) {
	var f DisplayName
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.Version != 1 || f.At.IsZero() || f.Name == "" || CleanDisplayName(f.Name) != f.Name {
		return nil, ErrThreadTitle
	}
	return &f, nil
}
