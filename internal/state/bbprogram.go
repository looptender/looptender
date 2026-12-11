package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

const BBProgramFileName = "bb-program.json"

const (
	bbProgramVersion  = 1
	maxBBProgramBytes = 64 << 10
)

type BBProgram struct {
	Version    int    `json:"version"`
	Path       string `json:"path"`
	SearchPath string `json:"searchPath"`
}

func LoadBBProgram(stateDir string) (*BBProgram, error) {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, BBProgramFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, maxBBProgramBytes+1))
	r.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxBBProgramBytes {
		return nil, fmt.Errorf("%s: too large", BBProgramFileName)
	}
	var p BBProgram
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("%s: not readable", BBProgramFileName)
	}
	if p.Version != bbProgramVersion || !filepath.IsAbs(p.Path) {
		return nil, fmt.Errorf("%s: not this build's record", BBProgramFileName)
	}
	return &p, nil
}

func SaveBBProgram(stateDir, path, searchPath string) error {
	if !filepath.IsAbs(path) {
		return errors.New("the BB program must be an absolute path")
	}
	if len(path)+len(searchPath) > maxBBProgramBytes/2 {
		return errors.New("the BB program's search path is too long to record")
	}
	b, err := json.Marshal(BBProgram{Version: bbProgramVersion, Path: path, SearchPath: searchPath})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+BBProgramFileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, filepath.Join(stateDir, BBProgramFileName)); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
