package projectnames

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/pinneddir"
)

const (
	FileName   = "project-names.json"
	lockName   = "project-names"
	MaxEntries = 500
	MaxName    = coordname.MaxNameChars
	maxBytes   = 512 << 10
)

var (
	ErrUnavailable = errors.New("the project names record cannot be read")
	ErrBusy        = errors.New("another change to the project names record is in progress")
	ErrName        = errors.New("a project name needs printable text of at most 80 characters")
	ErrProject     = errors.New("the project must be an existing folder")
	ErrCheckout    = errors.New("the project names record cannot be kept inside a Git checkout")
	ErrFull        = errors.New("the project names record would be too large; forget a folder's name first")
	ErrPathText    = errors.New("a folder whose path is not valid UTF-8 cannot be given a name")
)

type Entry struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

type record struct {
	Version  int              `json:"version"`
	Projects map[string]Entry `json:"projects"`
}

func Key(project string) (string, error) {
	if project == "" {
		return "", ErrProject
	}
	abs, err := filepath.Abs(project)
	if err != nil {
		return "", ErrProject
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", ErrProject
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return "", ErrProject
	}
	return filepath.Clean(real), nil
}

func CleanName(raw string) (string, error) {
	if utf8.RuneCountInString(strings.Join(strings.Fields(raw), " ")) > MaxName {
		return "", ErrName
	}
	name := coordname.Clean(raw)
	if name == "" || utf8.RuneCountInString(name) > MaxName {
		return "", ErrName
	}
	return name, nil
}

func readRecord(d *pinneddir.Dir) (record, error) {
	empty := record{Version: 1, Projects: map[string]Entry{}}
	b, err := d.ReadFile(FileName, maxBytes)
	if errors.Is(err, pinneddir.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return record{}, ErrUnavailable
	}
	var r record
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || r.Version != 1 || len(r.Projects) > MaxEntries {
		return record{}, ErrUnavailable
	}
	if r.Projects == nil {
		r.Projects = map[string]Entry{}
	}
	for k, e := range r.Projects {
		if !filepath.IsAbs(k) || filepath.Clean(k) != k || e.At.IsZero() {
			return record{}, ErrUnavailable
		}
		if n, err := CleanName(e.Name); err != nil || n != e.Name {
			return record{}, ErrUnavailable
		}
	}
	return r, nil
}

func Get(dir, project string) (Entry, bool, error) {
	key, err := Key(project)
	if err != nil {
		return Entry{}, false, err
	}
	if err := storeProblem(dir); err != nil {
		return Entry{}, false, err
	}
	d, err := pinneddir.Open(dir, false)
	if errors.Is(err, pinneddir.ErrNotExist) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, ErrUnavailable
	}
	defer d.Close()
	r, err := readRecord(d)
	if err != nil {
		return Entry{}, false, err
	}
	e, ok := r.Projects[key]
	return e, ok, nil
}

func storeProblem(dir string) error {
	if !filepath.IsAbs(dir) {
		return ErrUnavailable
	}
	if config.InsideCheckout(filepath.Join(filepath.Clean(dir), FileName)) {
		return ErrCheckout
	}
	return nil
}

func change(dir string, apply func(record) (record, bool)) (bool, error) {
	if err := storeProblem(dir); err != nil {
		return false, err
	}
	parent, err := pinneddir.Open(filepath.Dir(filepath.Clean(dir)), true)
	if err != nil {
		return false, ErrUnavailable
	}
	parent.Close()
	d, err := pinneddir.Open(dir, true)
	if err != nil {
		return false, ErrUnavailable
	}
	defer d.Close()
	f, err := d.OpenLock(lockName + ".lock")
	if err != nil {
		return false, ErrUnavailable
	}
	var l *lock.Lock
	for i := 0; i < 40; i++ {
		if l, err = lock.HoldOpen(f); err == nil || !errors.Is(err, lock.ErrHeld) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		f.Close()
		if errors.Is(err, lock.ErrHeld) {
			return false, ErrBusy
		}
		return false, ErrUnavailable
	}
	defer l.Release()
	r, err := readRecord(d)
	if err != nil {
		return false, err
	}
	next, changed := apply(r)
	if !changed {
		return false, nil
	}
	b, err := json.Marshal(next)
	if err != nil {
		return false, ErrUnavailable
	}
	if len(b) > maxBytes {
		return false, ErrFull
	}
	if err := d.WriteFile(FileName, b); err != nil {
		return false, ErrUnavailable
	}
	return true, nil
}

func Set(dir, project, name string, now time.Time) error {
	key, err := Key(project)
	if err != nil {
		return err
	}
	if !utf8.ValidString(key) {
		return ErrPathText
	}
	clean, err := CleanName(name)
	if err != nil {
		return err
	}
	_, err = change(dir, func(r record) (record, bool) {
		r.Projects[key] = Entry{Name: clean, At: now.UTC()}
		for len(r.Projects) > MaxEntries {
			oldest := ""
			keys := make([]string, 0, len(r.Projects))
			for k := range r.Projects {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if k != key && (oldest == "" || r.Projects[k].At.Before(r.Projects[oldest].At)) {
					oldest = k
				}
			}
			delete(r.Projects, oldest)
		}
		return r, true
	})
	return err
}

func Forget(dir, project string) (bool, error) {
	key, err := Key(project)
	if err != nil {
		abs, aerr := filepath.Abs(project)
		if project == "" || aerr != nil {
			return false, ErrProject
		}
		key = filepath.Clean(abs)
	}
	return change(dir, func(r record) (record, bool) {
		if _, ok := r.Projects[key]; !ok {
			return r, false
		}
		delete(r.Projects, key)
		return r, true
	})
}
