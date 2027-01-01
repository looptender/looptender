package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const MoveFileName = "move-request.json"

const moveFileLimit = 4096

type MoveRequest struct {
	ID          string    `json:"id"`
	Route       string    `json:"route"`
	From        string    `json:"from"`
	RequestedAt time.Time `json:"requestedAt"`
}

func LoadMove(stateDir string) (*MoveRequest, error) {
	return readMove(filepath.Join(stateDir, MoveFileName))
}

func SaveMove(stateDir string, m MoveRequest) error {
	if m.ID == "" || m.Route == "" || m.RequestedAt.IsZero() {
		return errors.New("move request incomplete")
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	path := filepath.Join(stateDir, MoveFileName)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New(MoveFileName + " is not a regular file")
	}
	m.RequestedAt = m.RequestedAt.UTC()
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'), 0o600)
}

func TakeMove(stateDir string) (*MoveRequest, error) {
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return nil, err
	}
	defer l.Release()
	path := filepath.Join(stateDir, MoveFileName)
	m, readErr := readMove(path)
	if m == nil && readErr == nil {
		return nil, nil
	}
	if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return m, readErr
}

func readMove(path string) (*MoveRequest, error) {
	raw, err := readPrivateSmall(path, MoveFileName)
	if raw == nil || err != nil {
		return nil, err
	}
	var m MoveRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil || d.Decode(new(any)) != io.EOF {
		return nil, errors.New(MoveFileName + " is not a move request")
	}
	if m.ID == "" || m.Route == "" || m.RequestedAt.IsZero() {
		return nil, errors.New(MoveFileName + " is incomplete")
	}
	return &m, nil
}

const MoveOutcomeFileName = "move-outcome.json"

const moveOutcomeClockSlack = time.Minute

type MoveOutcome struct {
	ID      string    `json:"id,omitempty"`
	Route   string    `json:"route,omitempty"`
	From    string    `json:"from,omitempty"`
	Outcome string    `json:"outcome"`
	Reason  string    `json:"reason"`
	At      time.Time `json:"at"`
}

var moveOutcomes = map[string]bool{"moved": true, "not_moved": true, "held": true, "failed": true, "refused": true}

var moveTokenRE = regexp.MustCompile(`^[a-z][a-z_]{0,39}$`)

var moveIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func validMoveOutcome(o MoveOutcome, now time.Time) bool {
	return moveOutcomes[o.Outcome] && moveTokenRE.MatchString(o.Reason) && !o.At.IsZero() && !o.At.After(now.Add(moveOutcomeClockSlack)) &&
		(o.ID == "" || moveIDRE.MatchString(o.ID)) &&
		(o.Route == "" || config.ValidRouteID(o.Route)) &&
		(o.From == "" || o.From == "primary" || config.ValidRouteID(o.From))
}

func SaveMoveOutcome(stateDir string, o MoveOutcome) error {
	o.At = o.At.UTC()
	if !validMoveOutcome(o, o.At) {
		return errors.New("move outcome incomplete or not understood")
	}
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	if len(b)+1 > moveFileLimit {
		return errors.New("move outcome too large")
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	path := filepath.Join(stateDir, MoveOutcomeFileName)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New(MoveOutcomeFileName + " is not a regular file")
	}
	return writeAtomic(path, append(b, '\n'), 0o600)
}

func LoadMoveOutcome(stateDir string, now time.Time) (*MoveOutcome, error) {
	raw, err := readPrivateSmall(filepath.Join(stateDir, MoveOutcomeFileName), MoveOutcomeFileName)
	if raw == nil || err != nil {
		return nil, err
	}
	var o MoveOutcome
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&o); err != nil || d.Decode(new(any)) != io.EOF || !validMoveOutcome(o, now) {
		return nil, errors.New(MoveOutcomeFileName + " is not a move outcome")
	}
	return &o, nil
}

func readPrivateSmall(path, name string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(name + " is not a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New(name + " is readable or writable by others")
	}
	if !ownedByUser(info) {
		return nil, errors.New(name + " is not owned by this user")
	}
	f, err := snapshot.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, moveFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > moveFileLimit {
		return nil, errors.New(name + " is too large")
	}
	return raw, nil
}

const PersonThreadsFileName = "person-threads.json"

type PersonThreads struct {
	Created   int       `json:"created"`
	LastAt    time.Time `json:"lastAt,omitempty"`
	Renewals  int       `json:"renewals,omitempty"`
	RenewedAt time.Time `json:"renewedAt,omitempty"`
}

func LoadPersonThreads(stateDir string) (PersonThreads, error) {
	raw, err := readPrivateSmall(filepath.Join(stateDir, PersonThreadsFileName), PersonThreadsFileName)
	if raw == nil || err != nil {
		return PersonThreads{}, err
	}
	var p PersonThreads
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil || d.Decode(new(any)) != io.EOF || p.Created < 0 || p.Renewals < 0 {
		return PersonThreads{}, errors.New(PersonThreadsFileName + " is not a count of threads started by a person's move")
	}
	return p, nil
}

func CountPersonThread(stateDir string, delta int, at time.Time) error {
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	p, err := LoadPersonThreads(stateDir)
	if err != nil {
		return err
	}
	p.Created += delta
	if p.Created < 0 {
		p.Created = 0
	}
	if delta > 0 {
		p.LastAt = at.UTC()
	}
	path := filepath.Join(stateDir, PersonThreadsFileName)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New(PersonThreadsFileName + " is not a regular file")
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'), 0o600)
}

func RenewPersonThreads(stateDir string, at time.Time) (PersonThreads, error) {
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return PersonThreads{}, err
	}
	defer l.Release()
	path := filepath.Join(stateDir, PersonThreadsFileName)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return PersonThreads{}, errors.New(PersonThreadsFileName + " is not a regular file")
	}
	before, _ := LoadPersonThreads(stateDir)
	p := PersonThreads{LastAt: before.LastAt, Renewals: before.Renewals + 1, RenewedAt: at.UTC()}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return PersonThreads{}, err
	}
	return p, writeAtomic(path, append(b, '\n'), 0o600)
}
