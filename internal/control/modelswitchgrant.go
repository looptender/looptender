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

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	ModelSwitchGrantIssuer  = "command_person_local"
	modelSwitchGrantVersion = 1
)

var ModelSwitchGrantDir = func() (string, error) { return userdir.State("panel", "model-switch-grants") }

var ErrModelSwitchNotGranted = errors.New("no model switch confirmed by a person matches this request")

type modelSwitchGrant struct {
	Version  int    `json:"version"`
	StateDir string `json:"stateDir"`
	SHA256   string `json:"sha256"`
	Issuer   string `json:"issuer"`
}

func modelSwitchGrantFor(stateDir string, request []byte) (dir, path string, g modelSwitchGrant, err error) {
	if dir, err = ModelSwitchGrantDir(); err != nil {
		return "", "", g, err
	}
	path, abs, err := grantPath(dir, stateDir)
	sum := sha256.Sum256(request)
	return dir, path, modelSwitchGrant{Version: modelSwitchGrantVersion, StateDir: abs, SHA256: hex.EncodeToString(sum[:]), Issuer: ModelSwitchGrantIssuer}, err
}

func IssueModelSwitch(stateDir, name string, request []byte) error {
	dir, path, g, err := modelSwitchGrantFor(stateDir, request)
	if err != nil {
		return err
	}
	if err := privateGrantDir(dir, true); err != nil {
		return err
	}
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	file := filepath.Join(stateDir, name)
	for _, p := range []string{path, file} {
		if info, err := snapshot.Lstat(p); err == nil && !info.Mode().IsRegular() {
			return errors.New(filepath.Base(p) + " is not a regular file")
		}
	}
	if err := writeAtomic(path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := writeAtomic(file, request, 0o600); err != nil {
		return errors.Join(err, removeExisting(path))
	}
	return nil
}

func ModelSwitchGranted(stateDir string, request []byte) error {
	dir, path, want, err := modelSwitchGrantFor(stateDir, request)
	if err != nil {
		return err
	}
	if err := privateGrantDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrModelSwitchNotGranted
		}
		return err
	}
	raw, err := readPrivateSmall(path, "the model switch grant")
	if err != nil {
		return err
	}
	var g modelSwitchGrant
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == nil || d.Decode(&g) != nil || d.Decode(new(any)) != io.EOF || g != want {
		return ErrModelSwitchNotGranted
	}
	return nil
}

func ConsumeModelSwitch(stateDir, name string, request []byte) error {
	_, path, _, err := modelSwitchGrantFor(stateDir, request)
	if err != nil {
		return err
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	file := filepath.Join(stateDir, name)
	if request != nil {
		now, err := snapshot.ReadRecord(file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(now, request) {
			return errors.New(name + " changed while it was read")
		}
	}
	return errors.Join(removeExisting(file), removeExisting(path))
}

func removeExisting(path string) error {
	if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
