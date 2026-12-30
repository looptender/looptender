package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	configFileRole      = "the configuration"
	fallbacksFileRole   = "the fallbacks file"
	routesFileRole      = "the standard route list"
	configChangedReason = "config_changed"
	configChangedNote   = "The configuration or a route file changed in a folder this loop's agent may write, so nothing it names was run. Your own edit counts too, and resuming alone holds the loop again. To go on, move it with looptender config move (looptender status prints the full command), read the copy, start the loop from it, then resume."
)

type recordedFile struct {
	Role   string `json:"role"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type configRecord struct {
	Version  int            `json:"version"`
	Loop     string         `json:"loop"`
	StateDir string         `json:"stateDir"`
	At       time.Time      `json:"at"`
	Files    []recordedFile `json:"files"`
	Folders  []string       `json:"folders"`
}

var configRecordDir = func() (string, error) { return userdir.State("config-locations") }

func configRecordPaths(path string) []string {
	dir, err := configRecordDir()
	if err != nil || path == "" {
		return nil
	}
	names := []string{filepath.Clean(path)}
	if real, err := canonicalFuturePath(path); err == nil && real != names[0] {
		names = append(names, real)
	}
	for i, name := range names {
		sum := sha256.Sum256([]byte(name))
		names[i] = filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	}
	return names
}

func loadConfigRecord(path string) *configRecord {
	for _, file := range configRecordPaths(path) {
		raw, err := os.ReadFile(file)
		var r configRecord
		if err == nil && json.Unmarshal(raw, &r) == nil && r.Version == 1 && filepath.IsAbs(r.StateDir) && len(r.Files) > 0 {
			return &r
		}
	}
	return nil
}

func (r *configRecord) save(path string) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	files := configRecordPaths(path)
	if len(files) == 0 {
		return errors.New("no user state directory")
	}
	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		if err := snapshot.WriteFileAtomic(file, raw, 0o600, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *configRecord) used(cfg *config.Config) []recordedFile {
	if r == nil {
		return nil
	}
	current := map[string]string{configFileRole: cfg.Path(), fallbacksFileRole: cfg.Loop.Fallbacks}
	if cfg.Loop.FollowsStandard() {
		current[routesFileRole], _ = config.StandardRoutesPath()
	}
	var out []recordedFile
	for _, f := range r.Files {
		if p := current[f.Role]; f.Role == configFileRole || p != "" && sameFolder(p, f.Path) {
			f.Path = p
			out = append(out, f)
		}
	}
	return out
}

func (r *configRecord) addFolders(f *serviceFolders) {
	if r == nil {
		return
	}
	for _, folder := range r.Folders {
		f.add(folder, "a folder the loop's agent may write")
	}
}

func configChanged(cfg *config.Config) (*configRecord, bool) {
	r := loadConfigRecord(cfg.Path())
	return r, slices.ContainsFunc(r.used(cfg), func(f recordedFile) bool {
		sum, ok := cfg.SourceSum(f.Path)
		return ok && sum != f.SHA256
	})
}

func configFileChanged(path string) (*configRecord, bool) {
	r := loadConfigRecord(path)
	if r == nil {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return r, false
	}
	sum := sha256.Sum256(raw)
	return r, slices.ContainsFunc(r.Files, func(f recordedFile) bool {
		return f.Role == configFileRole && f.SHA256 != hex.EncodeToString(sum[:])
	})
}

func recordConfigLocation(e env, cfg *config.Config) {
	r, changed := configChanged(cfg)
	if changed {
		return
	}
	next := configRecord{Version: 1, Loop: cfg.Loop.Name, StateDir: cfg.Loop.StateDir, At: time.Now().UTC()}
	if r != nil {
		next = *r
	}
	added := false
	for _, f := range locateConfig(cfg).writable {
		if slices.ContainsFunc(r.used(cfg), func(x recordedFile) bool { return x.Role == f.Role }) {
			continue
		}
		if sum, ok := cfg.SourceSum(f.Path); ok {
			f.SHA256, added = sum, true
			next.Files = append(slices.DeleteFunc(slices.Clone(next.Files), func(x recordedFile) bool { return x.Role == f.Role }), f)
		}
	}
	if !added {
		return
	}
	folders, _ := sandboxedFolders(cfg)
	for _, f := range folders.folders {
		if !slices.Contains(next.Folders, f.path) {
			next.Folders = append(next.Folders, f.path)
		}
	}
	if err := next.save(cfg.Path()); err != nil {
		e.errf("warning: where this configuration is could not be recorded, so a later change to it would not be noticed: %v", err)
	}
}

func holdChangedConfig(e env, r *configRecord, lease *ownerLease) int {
	if _, archived := archivedNow(r.StateDir); archived {
		return exitOK
	}
	if err := checkOwnership(r.StateDir, lease); err != nil {
		return ownershipError(e, err)
	}
	held := false
	if _, err := control.Update(r.StateDir, func(f *control.File) {
		if held = !f.AwaitingUser; held {
			f.AwaitingUser, f.Note, f.AwaitingOrigin = true, configChangedNote, nil
		}
	}); err != nil {
		e.errf("the configuration changed in a folder this loop's agent may write; nothing was run, and the hold could not be saved: %v", err)
		return exitFailed
	}
	if held {
		e.errf("%s", configChangedNote)
		_ = state.Append(r.StateDir, state.Event{Loop: r.Loop, Event: "control", Action: "await-user", Reason: configChangedReason})
	}
	return exitSkipped
}

func guardChangedConfig(e env, cfg *config.Config, dryRun bool, lease *ownerLease) (int, bool) {
	r, changed := configChanged(cfg)
	switch {
	case changed && dryRun:
		e.errf("%s", configChangedNote)
		return exitSkipped, true
	case changed:
		return holdChangedConfig(e, r, lease), true
	case !dryRun:
		recordConfigLocation(e, cfg)
	}
	return exitOK, false
}
