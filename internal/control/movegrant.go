package control

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	MoveGrantIssuer  = "studio_person_local"
	moveGrantVersion = 1
)

var MoveGrantDir = func() (string, error) { return userdir.State("panel", "move-grants") }

var (
	ErrMoveNotIssued   = errors.New("no move issued by a person's Looptender Studio session matches this request")
	ErrMoveGrantExpiry = errors.New("the move issued by Looptender Studio has expired")
)

type MoveGrant struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	StateDir  string    `json:"stateDir"`
	Route     string    `json:"route"`
	From      string    `json:"from"`
	IssuedAt  time.Time `json:"issuedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Issuer    string    `json:"issuer"`
}

func moveGrantPath(stateDir string) (string, string, error) {
	dir, err := MoveGrantDir()
	if err != nil {
		return "", "", err
	}
	path, _, err := grantPath(dir, stateDir)
	return dir, path, err
}

func grantPath(dir, stateDir string) (path, abs string, err error) {
	if abs, err = filepath.Abs(stateDir); err != nil {
		return "", "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(dir, hex.EncodeToString(sum[:16])+".json"), abs, nil
}

func privateGrantDir(dir string, create bool) error {
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("the move grant directory is not a directory")
	}
	if !ownedByUser(info) {
		return errors.New("the move grant directory is not owned by this user")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return errors.New("the move grant directory is readable or writable by others")
	}
	return nil
}

func IssueMove(stateDir string, m MoveRequest, ttl time.Duration) error {
	if m.ID == "" || m.Route == "" || m.RequestedAt.IsZero() || ttl <= 0 {
		return errors.New("move request incomplete")
	}
	dir, path, err := moveGrantPath(stateDir)
	if err != nil {
		return err
	}
	if err := privateGrantDir(dir, true); err != nil {
		return err
	}
	abs, _ := filepath.Abs(stateDir)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	m.RequestedAt = m.RequestedAt.UTC()
	g := MoveGrant{Version: moveGrantVersion, ID: m.ID, StateDir: abs, Route: m.Route, From: m.From, IssuedAt: m.RequestedAt, ExpiresAt: m.RequestedAt.Add(ttl), Issuer: MoveGrantIssuer}
	b, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		l.Release()
		return errors.New("the move grant is not a regular file")
	}
	if err := writeAtomic(path, append(b, '\n'), 0o600); err != nil {
		l.Release()
		return err
	}
	l.Release()
	if err := SaveMove(stateDir, m); err != nil {
		snapshot.Remove(path)
		return err
	}
	return nil
}

func WithdrawMove(stateDir, id string) error {
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	if m, err := readMove(filepath.Join(stateDir, MoveFileName)); err == nil && m != nil && m.ID == id {
		if err := snapshot.Remove(filepath.Join(stateDir, MoveFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_, path, err := moveGrantPath(stateDir)
	if err != nil {
		return err
	}
	if g, err := readMoveGrant(path); err == nil && g != nil && g.ID == id {
		if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func ClaimMoveGrant(stateDir string, m MoveRequest, now time.Time) error {
	dir, path, err := moveGrantPath(stateDir)
	if err != nil {
		return err
	}
	if err := privateGrantDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrMoveNotIssued
		}
		return err
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	g, err := readMoveGrant(path)
	if err != nil {
		return err
	}
	abs, _ := filepath.Abs(stateDir)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	if g == nil || g.Version != moveGrantVersion || g.Issuer != MoveGrantIssuer || g.ID != m.ID || g.StateDir != abs ||
		g.Route != m.Route || g.From != m.From || !g.IssuedAt.Equal(m.RequestedAt) {
		return ErrMoveNotIssued
	}
	if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !now.Before(g.ExpiresAt) || now.Before(g.IssuedAt) {
		return ErrMoveGrantExpiry
	}
	return nil
}

func readMoveGrant(path string) (*MoveGrant, error) {
	raw, err := readPrivateSmall(path, "the move grant")
	if raw == nil || err != nil {
		return nil, err
	}
	var g MoveGrant
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&g); err != nil || d.Decode(new(any)) != io.EOF {
		return nil, errors.New("the move grant is not a move issued by Looptender Studio")
	}
	return &g, nil
}
