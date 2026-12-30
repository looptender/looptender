package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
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

const configUnreadableNote = "Looptender's record of this loop's configuration cannot be read, so whether the file changed is not known and nothing it names was run. Resuming alone holds the loop again. To go on, move the configuration with looptender config move (looptender status prints the full command), read the copy, start the loop from it, then resume."

type recordedFile struct {
	Role    string `json:"role"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Planned string `json:"planned,omitempty"`
}

func (f recordedFile) holds(sum string) bool {
	return sum == f.SHA256 || f.Planned != "" && sum == f.Planned
}

type configRecord struct {
	Version  int            `json:"version"`
	Loop     string         `json:"loop"`
	StateDir string         `json:"stateDir"`
	At       time.Time      `json:"at"`
	Files    []recordedFile `json:"files"`
	Folders  []string       `json:"folders"`

	unreadable bool
}

var configRecordDir = func() (string, error) { return userdir.State("config-locations") }

func configRecordPaths(path string) []string {
	dir, err := configRecordDir()
	if err != nil || path == "" {
		return nil
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	names := []string{filepath.Clean(path)}
	if real, err := canonicalFuturePath(path); err == nil {
		for _, name := range []string{real, spelledOnDisk(real)} {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	for i, name := range names {
		sum := sha256.Sum256([]byte(name))
		names[i] = filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	}
	return names
}

func spelledOnDisk(path string) string {
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	parent, name := spelledOnDisk(parent), filepath.Base(path)
	info, err := os.Lstat(path)
	if err != nil {
		return filepath.Join(parent, name)
	}
	dir, err := os.Open(parent)
	if err != nil {
		return filepath.Join(parent, name)
	}
	defer dir.Close()
	names, _ := dir.Readdirnames(-1)
	if slices.Contains(names, name) {
		return filepath.Join(parent, name)
	}
	for _, other := range names {
		if x, err := os.Lstat(filepath.Join(parent, other)); err == nil && os.SameFile(x, info) {
			return filepath.Join(parent, other)
		}
	}
	return filepath.Join(parent, name)
}

func loadConfigRecord(path string) *configRecord {
	var broken *configRecord
	for _, file := range configRecordPaths(path) {
		raw, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var r configRecord
		if err == nil && json.Unmarshal(raw, &r) == nil && r.Version == 1 && filepath.IsAbs(r.StateDir) && len(r.Files) > 0 {
			return &r
		}
		broken = &configRecord{unreadable: true, Files: []recordedFile{{Role: configFileRole, Path: path}}}
	}
	return broken
}

func (r *configRecord) note() string {
	if r.unreadable {
		return configUnreadableNote
	}
	return configChangedNote
}

const (
	recordedDirUnloaded  = "The configuration cannot be loaded, so the loop's state folder on record is used: %s. Repair the file, or put your copy back, before moving it with looptender config move."
	recordedDirRenamed   = "The configuration names another state folder, so the loop's state folder on record is used: %s. Put state_dir back before starting the loop from a moved copy, or it starts without what is saved here."
	recordedDirUncertain = "Looptender's record of this loop's configuration cannot be read, so whether the loop used another state folder before is not known. "
)

func recordedStateConfig(path string, cfg *config.Config) (*config.Config, string) {
	r := loadConfigRecord(path)
	if r == nil || r.unreadable {
		return nil, ""
	}
	if cfg == nil {
		return config.NotLoaded(path, r.Loop, r.StateDir), fmt.Sprintf(recordedDirUnloaded, r.StateDir)
	}
	if _, changed := configChanged(cfg); !changed || samePath(r.StateDir, cfg.Loop.StateDir) {
		return nil, ""
	}
	recorded := *cfg
	recorded.Loop.StateDir = r.StateDir
	if r.Loop != "" {
		recorded.Loop.Name = r.Loop
	}
	return &recorded, fmt.Sprintf(recordedDirRenamed, r.StateDir)
}

func clientHoldConfig(entry registry.Entry) (*config.Config, bool) {
	if cfg, ok := clientConfig(entry); ok {
		return cfg, true
	}
	r := loadConfigRecord(entry.ConfigPath)
	if r == nil || r.unreadable || r.Loop != entry.Loop {
		return nil, false
	}
	if dir, err := canonicalFuturePath(r.StateDir); err != nil || dir != entry.StateDir {
		return nil, false
	}
	return config.NotLoaded(entry.ConfigPath, entry.Loop, entry.StateDir), true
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
	return r, r != nil && (r.unreadable || !cfg.IsLoaded()) || slices.ContainsFunc(r.used(cfg), func(f recordedFile) bool {
		sum, ok := cfg.SourceSum(f.Path)
		return ok && !f.holds(sum)
	})
}

func configFileChanged(path string) (*configRecord, bool) {
	r := loadConfigRecord(path)
	if r == nil {
		return nil, false
	}
	return r, r.unreadable || slices.ContainsFunc(r.Files, func(f recordedFile) bool {
		if f.Role == configFileRole {
			f.Path = path
		}
		raw, err := os.ReadFile(f.Path)
		sum := sha256.Sum256(raw)
		return err == nil && !f.holds(hex.EncodeToString(sum[:]))
	})
}

func planRecordedConfigEdit(cfg *config.Config, after string) error {
	r, changed := configChanged(cfg)
	if changed {
		return errors.New("the configuration changed since it was recorded")
	}
	return r.updateConfigFile(cfg, func(f *recordedFile) { f.SHA256, f.Planned = cfg.SourceDigest(), after })
}

func settleRecordedConfigEdit(cfg *config.Config) error {
	r, changed := configChanged(cfg)
	if changed {
		return errors.New("the configuration changed since it was recorded")
	}
	return r.updateConfigFile(cfg, func(f *recordedFile) { f.SHA256, f.Planned = cfg.SourceDigest(), "" })
}

func (r *configRecord) updateConfigFile(cfg *config.Config, set func(*recordedFile)) error {
	if r == nil {
		return nil
	}
	i := slices.IndexFunc(r.Files, func(f recordedFile) bool { return f.Role == configFileRole })
	if i < 0 {
		return nil
	}
	set(&r.Files[i])
	return r.save(cfg.Path())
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

func holdChangedConfig(e env, r *configRecord, stateDir string, lease *ownerLease) int {
	if r.StateDir != "" {
		stateDir = r.StateDir
	}
	if stateDir == "" {
		e.errf("%s", r.note())
		return exitSkipped
	}
	if _, archived := archivedNow(stateDir); archived {
		return exitOK
	}
	if err := checkOwnership(stateDir, lease); err != nil {
		return ownershipError(e, err)
	}
	held := false
	if _, err := control.Update(stateDir, func(f *control.File) {
		if held = !f.AwaitingUser; held {
			f.AwaitingUser, f.Note, f.AwaitingOrigin = true, r.note(), nil
		}
	}); err != nil {
		e.errf("the configuration changed in a folder this loop's agent may write; nothing was run, and the hold could not be saved: %v", err)
		return exitFailed
	}
	if held {
		e.errf("%s", r.note())
		_ = state.Append(stateDir, state.Event{Loop: r.Loop, Event: "control", Action: "await-user", Reason: configChangedReason})
		self := &config.Config{Loop: config.Loop{Name: r.Loop, StateDir: stateDir}}
		awayForward(e.ctx, self, report.Event{Type: "await_user", Loop: r.Loop, Text: r.note(), At: time.Now().UTC(), Data: map[string]any{"hold": configChangedReason}})
	}
	return exitSkipped
}

func guardChangedConfig(e env, cfg *config.Config, dryRun bool, lease *ownerLease) (int, bool) {
	r, changed := configChanged(cfg)
	switch {
	case changed && dryRun:
		e.errf("%s", r.note())
		return exitSkipped, true
	case changed:
		return holdChangedConfig(e, r, cfg.Loop.StateDir, lease), true
	case !dryRun:
		recordConfigLocation(e, cfg)
	}
	return exitOK, false
}

func refuseChangedConfig(e env, cfg *config.Config, command string) bool {
	r, changed := configChanged(cfg)
	if changed {
		e.errf("%s refused: %s", command, r.note())
	}
	return changed
}

func holdUnloadedConfig(e env, path string, dryRun bool) (int, bool) {
	r, changed := configFileChanged(path)
	if !changed {
		return 0, false
	}
	if dryRun {
		e.errf("%s", r.note())
		return exitSkipped, true
	}
	return holdChangedConfig(e, r, "", nil), true
}
