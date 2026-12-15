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
	"time"
)

const LoopRoleName = "loop-role.json"

const (
	RoleCoordinator = "coordinator"
	RoleTask        = "task"
)

var ErrLoopRole = errors.New("loop role record unavailable")

type LoopRole struct {
	Version int       `json:"version"`
	Role    string    `json:"role"`
	Project string    `json:"project,omitempty"`
	Number  int       `json:"number,omitempty"`
	At      time.Time `json:"at"`
}

func validLoopRole(r LoopRole) bool {
	if r.Role != RoleCoordinator && r.Role != RoleTask {
		return false
	}
	if r.Project != CleanDisplayName(r.Project) || r.Number < 0 || r.Number > 999 {
		return false
	}
	return (r.Project == "") == (r.Number == 0)
}

func pinnedStateDir(dir string) (*os.Root, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, ErrLoopRole
	}
	clean := filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(clean); err != nil || real != clean {
		return nil, ErrLoopRole
	}
	before, err := os.Lstat(clean)
	if err != nil || !before.IsDir() {
		return nil, ErrLoopRole
	}
	root, err := os.OpenRoot(clean)
	if err != nil {
		return nil, ErrLoopRole
	}
	after, err := root.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		root.Close()
		return nil, ErrLoopRole
	}
	return root, nil
}

func SaveLoopRole(dir string, r LoopRole, now time.Time) error {
	r.Version, r.At = 1, now.UTC()
	if !validLoopRole(r) {
		return ErrLoopRole
	}
	b, err := json.Marshal(r)
	if err != nil {
		return ErrLoopRole
	}
	root, err := pinnedStateDir(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(LoopRoleName); err == nil && !info.Mode().IsRegular() {
		return ErrLoopRole
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrLoopRole
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return ErrLoopRole
	}
	tmp := "." + LoopRoleName + "-" + hex.EncodeToString(suffix)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|openNoFollow, 0o600)
	if err != nil {
		return ErrLoopRole
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, LoopRoleName)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return ErrLoopRole
	}
	return nil
}

func LoadLoopRole(dir string) (*LoopRole, error) {
	root, err := pinnedStateDir(dir)
	if err != nil {
		if _, serr := os.Lstat(dir); filepath.IsAbs(dir) && errors.Is(serr, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(LoopRoleName)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxThreadTitleBytes {
		return nil, ErrLoopRole
	}
	f, err := root.OpenFile(LoopRoleName, os.O_RDONLY|openNoFollow|openNonBlock, 0)
	if err != nil {
		return nil, ErrLoopRole
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() > maxThreadTitleBytes {
		return nil, ErrLoopRole
	}
	b, err := io.ReadAll(io.LimitReader(f, maxThreadTitleBytes+1))
	if err != nil || len(b) > maxThreadTitleBytes {
		return nil, ErrLoopRole
	}
	var r LoopRole
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF || r.Version != 1 || r.At.IsZero() || !validLoopRole(r) {
		return nil, ErrLoopRole
	}
	return &r, nil
}
