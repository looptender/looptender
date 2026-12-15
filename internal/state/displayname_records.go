package state

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/pinneddir"
)

const (
	DisplayNamePreviousName = "display-name-previous.json"
	DisplayNameLockName     = "display-name.lock"
)

var (
	ErrDisplayNamePrevious = errors.New("previous display name unavailable")
	ErrNameRecords         = errors.New("the loop's state folder cannot be used safely")
)

const (
	nameLockWait = 5 * time.Second
	nameLockStep = 20 * time.Millisecond
)

var renameIDPattern = regexp.MustCompile(`^r[0-9a-f]{16}$`)

func ValidRenameID(id string) bool { return renameIDPattern.MatchString(id) }

type DisplayNamePrevious struct {
	Version  int       `json:"version"`
	ID       string    `json:"id"`
	Name     string    `json:"name,omitempty"`
	Source   string    `json:"source,omitempty"`
	At       time.Time `json:"at,omitzero"`
	Absent   bool      `json:"absent,omitempty"`
	Replaced string    `json:"replaced"`
	Renamed  time.Time `json:"renamed"`
}

func validDisplayNameSource(source string) bool {
	return source == DisplayNameSet || source == DisplayNameInherited || AutoDisplayNameSource(source)
}

func validPrevious(p DisplayNamePrevious) bool {
	if p.Version != 1 || !ValidRenameID(p.ID) || p.Renamed.IsZero() || p.Replaced == "" || CleanDisplayName(p.Replaced) != p.Replaced {
		return false
	}
	if p.Absent {
		return p.Name == "" && p.Source == "" && p.At.IsZero()
	}
	return p.Name != "" && CleanDisplayName(p.Name) == p.Name && validDisplayNameSource(p.Source) && !p.At.IsZero()
}

func (p DisplayNamePrevious) Record() *DisplayName {
	if p.Absent {
		return nil
	}
	return &DisplayName{Version: 1, Name: p.Name, Source: p.Source, At: p.At}
}

func (p DisplayNamePrevious) Current(dn *DisplayName) bool {
	return dn != nil && dn.Name == p.Replaced && dn.Source == DisplayNameSet && dn.At.Equal(p.Renamed)
}

type NameRecords struct {
	d    *pinneddir.Dir
	held *lock.Lock
}

func OpenNameRecords(dir string) (*NameRecords, error) {
	d, err := pinneddir.Open(dir, false)
	if err != nil {
		return nil, ErrNameRecords
	}
	return lockNameRecords(d, outsideCheckout)
}

func openNameRecordsFollowing(dir string, checkout bool) (*NameRecords, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, ErrNameRecords
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, ErrNameRecords
	}
	d, err := pinneddir.Open(real, false)
	if err != nil {
		return nil, ErrNameRecords
	}
	if !checkout {
		return lockNameRecords(d, nil)
	}
	return lockNameRecords(d, func(d *pinneddir.Dir) bool {
		in, err := d.InsideCheckout()
		if errors.Is(err, pinneddir.ErrUnavailable) {
			return !config.InsideCheckout(filepath.Join(real, DisplayNameName))
		}
		return err == nil && !in
	})
}

func outsideCheckout(d *pinneddir.Dir) bool {
	in, err := d.InsideCheckout()
	return err == nil && !in
}

func lockNameRecords(d *pinneddir.Dir, outside func(*pinneddir.Dir) bool) (*NameRecords, error) {
	if outside != nil && !outside(d) {
		d.Close()
		return nil, ErrNameRecords
	}
	f, err := d.OpenLock(DisplayNameLockName)
	if err != nil {
		d.Close()
		return nil, ErrNameRecords
	}
	held, err := lock.HoldOpen(f)
	for waited := time.Duration(0); errors.Is(err, lock.ErrHeld) && waited < nameLockWait; waited += nameLockStep {
		time.Sleep(nameLockStep)
		held, err = lock.HoldOpen(f)
	}
	if err != nil {
		f.Close()
		d.Close()
		return nil, ErrNameRecords
	}
	n := &NameRecords{d: d, held: held}
	if outside != nil && !outside(d) {
		n.Close()
		return nil, ErrNameRecords
	}
	return n, nil
}

func ReadNameRecords(dir string) (*NameRecords, error) {
	d, err := pinneddir.Open(dir, false)
	if err != nil {
		return nil, ErrNameRecords
	}
	return &NameRecords{d: d}, nil
}

func (n *NameRecords) OutsideCheckout() bool { return outsideCheckout(n.d) }

func (n *NameRecords) Close() {
	if n.held != nil {
		_ = n.held.Release()
	}
	_ = n.d.Close()
}

func (n *NameRecords) raw(name string) ([]byte, error) {
	b, err := n.d.ReadFile(name, maxThreadTitleBytes)
	if errors.Is(err, pinneddir.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrNameRecords
	}
	return b, nil
}

func (n *NameRecords) DisplayName() (*DisplayName, error) {
	b, err := n.raw(DisplayNameName)
	if err != nil || b == nil {
		return nil, err
	}
	return parseDisplayName(b)
}

func parsePrevious(b []byte) (*DisplayNamePrevious, error) {
	var p DisplayNamePrevious
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || !validPrevious(p) {
		return nil, ErrDisplayNamePrevious
	}
	return &p, nil
}

func (n *NameRecords) Previous() (*DisplayNamePrevious, error) {
	b, err := n.raw(DisplayNamePreviousName)
	if err != nil || b == nil {
		return nil, err
	}
	return parsePrevious(b)
}

func newRenameID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "r" + hex.EncodeToString(b), nil
}

func (n *NameRecords) writeDisplayName(name, source string, now time.Time) error {
	name = CleanDisplayName(name)
	if n.held == nil || name == "" || !validDisplayNameSource(source) {
		return ErrThreadTitle
	}
	b, err := json.Marshal(DisplayName{Version: 1, Name: name, Source: source, At: now.UTC()})
	if err != nil {
		return ErrThreadTitle
	}
	if err := n.d.WriteFile(DisplayNameName, append(b, '\n')); err != nil {
		return ErrNameRecords
	}
	return nil
}

func SaveDisplayName(dir, name, source string, now time.Time) error {
	if CleanDisplayName(name) == "" || !validDisplayNameSource(source) {
		return ErrThreadTitle
	}
	n, err := openNameRecordsFollowing(dir, false)
	if err != nil {
		return err
	}
	defer n.Close()
	return n.writeDisplayName(name, source, now)
}

func saveDisplayNameIfAbsent(dir, name, source string, now time.Time) error {
	if CleanDisplayName(name) == "" || !validDisplayNameSource(source) {
		return ErrThreadTitle
	}
	if _, err := os.Lstat(filepath.Join(dir, DisplayNameName)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrNameRecords
	}
	n, err := openNameRecordsFollowing(dir, true)
	if err != nil {
		return err
	}
	defer n.Close()
	b, err := n.raw(DisplayNameName)
	if err != nil || b != nil {
		return err
	}
	return n.writeDisplayName(name, source, now)
}

func (n *NameRecords) Rename(was *DisplayName, to string, now time.Time) (DisplayNamePrevious, error) {
	if n.held == nil {
		return DisplayNamePrevious{}, ErrNameRecords
	}
	id, err := newRenameID()
	if err != nil {
		return DisplayNamePrevious{}, ErrDisplayNamePrevious
	}
	renamed := now.UTC()
	p := DisplayNamePrevious{Version: 1, ID: id, Absent: was == nil, Replaced: CleanDisplayName(to), Renamed: renamed}
	if was != nil {
		p.Name, p.Source, p.At = was.Name, was.Source, was.At.UTC()
	}
	if !validPrevious(p) || p.Replaced != to {
		return DisplayNamePrevious{}, ErrDisplayNamePrevious
	}
	prevBytes, err := json.Marshal(p)
	if err != nil {
		return DisplayNamePrevious{}, ErrDisplayNamePrevious
	}
	kept, err := n.raw(DisplayNamePreviousName)
	if err != nil {
		return DisplayNamePrevious{}, err
	}
	if err := n.d.WriteFile(DisplayNamePreviousName, append(prevBytes, '\n')); err != nil {
		return DisplayNamePrevious{}, ErrNameRecords
	}
	if err := n.writeDisplayName(p.Replaced, DisplayNameSet, renamed); err != nil {
		if kept != nil {
			_ = n.d.WriteFile(DisplayNamePreviousName, kept)
		} else {
			_ = n.d.Remove(DisplayNamePreviousName)
		}
		return DisplayNamePrevious{}, ErrNameRecords
	}
	return p, nil
}

func (n *NameRecords) Undo(p DisplayNamePrevious) error {
	if n.held == nil {
		return ErrNameRecords
	}
	if !validPrevious(p) {
		return ErrDisplayNamePrevious
	}
	if p.Absent {
		if err := n.d.Remove(DisplayNameName); err != nil {
			return ErrNameRecords
		}
	} else if err := n.writeDisplayName(p.Name, p.Source, p.At); err != nil {
		return err
	}
	if err := n.d.Remove(DisplayNamePreviousName); err != nil {
		return ErrNameRecords
	}
	return nil
}
