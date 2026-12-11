package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/lock"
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
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return m, readErr
}

func readMove(path string) (*MoveRequest, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(MoveFileName + " is not a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New(MoveFileName + " is readable or writable by others")
	}
	if !ownedByUser(info) {
		return nil, errors.New(MoveFileName + " is not owned by this user")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, moveFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > moveFileLimit {
		return nil, errors.New(MoveFileName + " is too large")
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
