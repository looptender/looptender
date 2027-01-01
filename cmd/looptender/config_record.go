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
	"github.com/looptender/looptender/internal/lock"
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

const configUnloadedNote = "The configuration cannot be loaded, so nothing it names was run. Repair the file, or put your copy back."

const configGoneNote = "The configuration or a route file this loop uses is gone, so nothing was run. To go on, put your copy back, then resume. A copy that differs from the file on record counts as a change; looptender status then prints how to move it."

const configClosedNote = "The configuration or a route file this loop uses is there but cannot be read, so nothing was run. To go on, make it readable or put your copy back, then resume. A copy that differs from the file on record counts as a change; looptender status then prints how to move it."

const configMoveLinked = "%s is a link to another loop's configuration, %s (loop %s), so moving it would move that loop's. Remove the link and put this loop's own file back, then run this again"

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
	MovedTo  string         `json:"movedTo,omitempty"`

	StateFolder string `json:"stateFolder,omitempty"`

	unreadable bool
	unrecorded bool
	replaced   bool
	edited     bool
	gone       bool
	unloaded   bool
	closed     bool
	loaded     *config.Config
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
		names[i] = configRecordIn(dir, name)
	}
	return names
}

func configRecordIn(dir, name string) string {
	sum := sha256.Sum256([]byte(name))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
}

func configRecordFile(name string) string {
	dir, err := configRecordDir()
	if err != nil {
		return ""
	}
	return configRecordIn(dir, name)
}

func spelledOnDisk(path string) string {
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	parent, name := spelledOnDisk(parent), filepath.Base(path)
	info, err := snapshot.Lstat(path)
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
		if x, err := snapshot.Lstat(filepath.Join(parent, other)); err == nil && os.SameFile(x, info) {
			return filepath.Join(parent, other)
		}
	}
	return filepath.Join(parent, name)
}

func loadConfigRecord(path string) *configRecord {
	if l, linked := linkedToAnother(path); linked {
		return l.record
	}
	var broken *configRecord
	for _, file := range configRecordPaths(path) {
		r, err := readConfigRecord(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			return r
		}
		broken = &configRecord{unreadable: true, Files: []recordedFile{{Role: configFileRole, Path: path}}}
	}
	return broken
}

func (r *configRecord) note() string {
	if r.unreadable {
		return configUnreadableNote
	}
	if r.unloaded {
		return configUnloadedNote
	}
	if r.gone {
		return configGoneNote
	}
	if r.closed {
		return configClosedNote
	}
	if r.replaced && !r.edited {
		return stateFolderNote
	}
	return configChangedNote
}

const (
	recordedDirUnloaded    = "The configuration cannot be loaded, so the loop's state folder on record is used: %s. Repair the file, or put your copy back, before moving it with looptender config move."
	recordedDirRenamed     = "The configuration names another state folder, so the loop's state folder on record is used: %s. Put state_dir back before starting the loop from a moved copy, or it starts without what is saved here."
	recordedRoutesUnloaded = "A route file of the configuration cannot be loaded. The state folder the configuration names is used: %s. Repair that file, or put your copy back."
	registeredDirUnloaded  = "The configuration cannot be loaded, so the state folder the loop registry names for it is used: %s. Repair the file, or put your copy back."
	recordedDirRegistered  = " The loop registry names another state folder for this configuration, and nothing is saved there: %s."
	recordedDirUncertain   = "Looptender's record of this loop's configuration cannot be read, so whether the loop used another state folder before is not known. "
)

func (r *configRecord) state(path string, cfg *config.Config) (loop, dir string, fromFile bool) {
	loop, dir, fromFile = r.namedState(path, cfg)
	if f := r.folder(path, dir); f.replaced() {
		dir = f.own
	}
	return loop, dir, fromFile
}

func (r *configRecord) folder(path, dir string) stateFolder {
	if r != nil && r.unrecorded {
		r = nil
	}
	return stateFolderOf(path, r, dir)
}

func lostStateFolder(path string, cfg *config.Config) string {
	if l, linked := linkedToAnother(path); linked {
		return l.lost(path)
	}
	r := loadConfigRecord(path)
	var dir string
	switch {
	case r != nil:
		_, dir, _ = r.namedState(path, cfg)
	case cfg != nil:
		dir = cfg.Loop.StateDir
	default:
		_, dir, _, _ = config.MainFile(path)
	}
	if f := r.folder(path, dir); f.replaced() && f.own == "" {
		return f.where() + ", and the loop's own folder is not in its place or not known. Nothing was written there. " + f.fix()
	}
	return ""
}

func (r *configRecord) namedState(path string, cfg *config.Config) (loop, dir string, fromFile bool) {
	var sum string
	if cfg != nil {
		loop, dir, sum = cfg.Loop.Name, cfg.Loop.StateDir, cfg.SourceDigest()
	} else {
		loop, dir, sum, _ = config.MainFile(path)
	}
	if dir != "" && (r.unreadable || r.mainFileHolds(sum)) {
		return loop, dir, true
	}
	return r.Loop, r.StateDir, false
}

func (r *configRecord) mainFileHolds(sum string) bool {
	return !slices.ContainsFunc(r.Files, func(f recordedFile) bool { return f.Role == configFileRole && !f.holds(sum) })
}

func recordedStateConfig(path string, cfg *config.Config) (*config.Config, string) {
	if l, linked := linkedToAnother(path); linked {
		return l.state(path)
	}
	r := loadConfigRecord(path)
	if cfg == nil && (r == nil || r.unreadable) {
		return unrecordedStateConfig(path, r != nil)
	}
	if r == nil {
		r = &configRecord{unrecorded: true, Loop: cfg.Loop.Name, StateDir: cfg.Loop.StateDir}
	}
	loop, dir, fromFile := r.namedState(path, cfg)
	if f := r.folder(path, dir); f.replaced() {
		if f.own == "" {
			return nil, ""
		}
		recorded := config.NotLoaded(path, loop, f.own)
		if cfg != nil {
			own := *cfg
			own.Loop.Name, own.Loop.StateDir = loop, f.own
			recorded = &own
		}
		return recorded, f.ownFolderUsed()
	}
	if r.unrecorded || r.unreadable {
		return nil, ""
	}
	if cfg == nil {
		if fromFile {
			return config.NotLoaded(path, loop, dir), fmt.Sprintf(recordedRoutesUnloaded, dir)
		}
		return config.NotLoaded(path, loop, dir), fmt.Sprintf(recordedDirUnloaded, dir) + registeredElsewhere(path, dir)
	}
	if fromFile || samePath(dir, cfg.Loop.StateDir) {
		return nil, ""
	}
	recorded := *cfg
	recorded.Loop.StateDir = dir
	if loop != "" {
		recorded.Loop.Name = loop
	}
	return &recorded, fmt.Sprintf(recordedDirRenamed, dir) + registeredElsewhere(path, dir)
}

func unrecordedStateConfig(path string, uncertain bool) (*config.Config, string) {
	why := ""
	if uncertain {
		why = recordedDirUncertain
	}
	if loop, dir, _, err := config.MainFile(path); err == nil {
		f := stateFolderOf(path, nil, dir)
		switch {
		case !f.replaced():
			return config.NotLoaded(path, loop, dir), why + fmt.Sprintf(recordedRoutesUnloaded, dir)
		case f.own == "":
			return nil, ""
		}
		return config.NotLoaded(path, loop, f.own), why + f.ownFolderUsed()
	}
	entry, registered := registeredEntry(path)
	if !registered || !folderInPlace(entry.StateDir) {
		return nil, ""
	}
	return config.NotLoaded(path, entry.Loop, entry.StateDir), why + fmt.Sprintf(registeredDirUnloaded, entry.StateDir)
}

func registeredElsewhere(path, dir string) string {
	if entry, ok := registeredEntry(path); ok && !samePath(entry.StateDir, dir) {
		return fmt.Sprintf(recordedDirRegistered, entry.StateDir)
	}
	return ""
}

func clientHoldConfig(entry registry.Entry) (*config.Config, bool) {
	if cfg, ok := clientConfig(entry); ok {
		return cfg, true
	}
	if _, linked := linkedToAnother(entry.ConfigPath); linked {
		return config.NotLoaded(entry.ConfigPath, entry.Loop, entry.StateDir), folderInPlace(entry.StateDir)
	}
	r := loadConfigRecord(entry.ConfigPath)
	loop, recorded := entry.Loop, entry.StateDir
	if r != nil && !r.unreadable {
		loop, recorded, _ = r.state(entry.ConfigPath, nil)
	} else if name, dir, _, err := config.MainFile(entry.ConfigPath); err == nil {
		loop, recorded = name, dir
		if f := stateFolderOf(entry.ConfigPath, nil, dir); f.replaced() {
			recorded = f.own
		}
	} else if !folderInPlace(entry.StateDir) {
		return nil, false
	}
	if recorded == "" {
		return nil, false
	}
	if dir, err := canonicalFuturePath(recorded); err != nil || dir != entry.StateDir || loop != entry.Loop {
		return nil, false
	}
	return config.NotLoaded(entry.ConfigPath, entry.Loop, entry.StateDir), true
}

func refuseOtherStateFolder(e env, cfg *config.Config, command string) bool {
	if lost := lostStateFolder(cfg.Path(), cfg); lost != "" {
		e.errf("%s refused: %s", command, lost)
		return true
	}
	recorded, _ := recordedStateConfig(cfg.Path(), cfg)
	if recorded == nil {
		return refuseUnsettledHold(e, cfg, command)
	}
	e.errf("%s refused: the configuration names another state folder than the one on record (%s), and nothing was written to either. %s", command, recorded.Loop.StateDir, configChangedNote)
	return true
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

func readConfigRecord(file string) (*configRecord, error) {
	raw, err := snapshot.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var r configRecord
	if json.Unmarshal(raw, &r) != nil || r.Version != 1 || !filepath.IsAbs(r.StateDir) || len(r.Files) == 0 {
		return nil, errors.New("not a record of a configuration")
	}
	return &r, nil
}

func (r *configRecord) linkedElsewhere(path string) error {
	if r == nil || r.unreadable {
		return nil
	}
	real, err := canonicalFuturePath(path)
	if err != nil {
		return err
	}
	for _, file := range configRecordPaths(path) {
		if other, err := readConfigRecord(file); err == nil && (other.Loop != r.Loop || !samePath(other.StateDir, r.StateDir)) {
			return fmt.Errorf(configMoveLinked, path, real, other.Loop)
		}
	}
	dir, err := registryDirectory("")
	if err != nil {
		return nil
	}
	entries, err := registry.Load(dir)
	if err != nil {
		return nil
	}
	at := 0
	var owner *registry.Entry
	for i, entry := range entries.Entries {
		if resolved, err := canonicalFuturePath(entry.ConfigPath); err != nil || resolved != real {
			continue
		}
		at++
		if entry.ConfigPath == real {
			owner = &entries.Entries[i]
		}
	}
	if owner != nil && (at > 1 || owner.Loop != r.Loop) {
		return fmt.Errorf(configMoveLinked, path, real, owner.Loop)
	}
	return nil
}

func (r *configRecord) noteMove(from, to string) error {
	if r == nil || r.unreadable {
		return nil
	}
	for _, file := range configRecordPaths(from) {
		noted, err := readConfigRecord(file)
		if err != nil || noted.Loop != r.Loop || noted.StateDir != r.StateDir {
			continue
		}
		noted.MovedTo = to
		raw, err := json.Marshal(noted)
		if err != nil {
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
	if r == nil && !cfg.IsLoaded() {
		return &configRecord{unloaded: true}, true
	}
	edited := r != nil && (r.unreadable || !cfg.IsLoaded()) || slices.ContainsFunc(r.used(cfg), func(f recordedFile) bool {
		sum, ok := cfg.SourceSum(f.Path)
		return ok && !f.holds(sum)
	})
	_, replaced := replacedStateFolder(cfg, r)
	return r.found(cfg.Loop.Name, cfg.Loop.StateDir, edited, replaced)
}

func configFileChanged(path string) (*configRecord, bool) {
	r := loadConfigRecord(path)
	loop, dir, _, err := config.MainFile(path)
	if err != nil && r != nil {
		loop, dir = r.Loop, r.StateDir
	}
	return r.found(loop, dir, r != nil && r.filesChanged(path), stateFolderOf(path, r, dir).replaced())
}

func (r *configRecord) found(loop, stateDir string, edited, replaced bool) (*configRecord, bool) {
	if r == nil && replaced {
		r = &configRecord{unrecorded: true, Loop: loop, StateDir: stateDir}
	}
	if r != nil {
		r.edited, r.replaced = edited, replaced
	}
	return r, edited || replaced
}

func (r *configRecord) filesChanged(path string) bool {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && !r.unreadable {
		r.gone = true
		return r.MovedTo == ""
	}
	return r.unreadable || slices.ContainsFunc(r.Files, func(f recordedFile) bool {
		if f.Role == configFileRole {
			f.Path = path
		}
		raw, err := snapshot.ReadRegular(f.Path, config.MaxFileBytes)
		if errors.Is(err, os.ErrNotExist) {
			r.gone = true
			return true
		}
		if err != nil && closedFile(f.Path) {
			r.closed = !r.unreadable
			return true
		}
		sum := sha256.Sum256(raw)
		return err == nil && !f.holds(hex.EncodeToString(sum[:]))
	})
}

func closedFile(path string) bool {
	if _, err := os.Lstat(path); err != nil {
		return errors.Is(err, os.ErrPermission)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	f, err := snapshot.OpenRegular(path)
	if err == nil {
		f.Close()
	}
	return errors.Is(err, os.ErrPermission)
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
	stale := r != nil && (r.Loop != cfg.Loop.Name || !samePath(r.StateDir, cfg.Loop.StateDir))
	if stale {
		next.Loop, next.StateDir, next.StateFolder = cfg.Loop.Name, cfg.Loop.StateDir, ""
	}
	if _, err := os.Stat(next.StateDir); err == nil {
		if f := stateFolderOf(cfg.Path(), &next, next.StateDir); f.known && f.own != next.StateFolder {
			next.StateFolder, stale = f.own, stale || r != nil
		}
	}
	for _, f := range locateConfig(cfg).writable {
		if slices.ContainsFunc(r.used(cfg), func(x recordedFile) bool { return x.Role == f.Role }) {
			continue
		}
		if sum, ok := cfg.SourceSum(f.Path); ok {
			f.SHA256, stale = sum, true
			next.Files = append(slices.DeleteFunc(slices.Clone(next.Files), func(x recordedFile) bool { return x.Role == f.Role }), f)
		}
	}
	if !stale {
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

func holdChangedConfig(e env, r *configRecord, path, loop, stateDir string, lease *ownerLease) int {
	if stateDir == "" {
		e.errf("%s", r.note())
		if r.replaced {
			f := r.folder(path, r.StateDir)
			e.errf("%s. %s", f.where(), f.fix())
			noticeLostStateFolder(e.ctx, path, loop, r.loaded)
		}
		return exitSkipped
	}
	if _, archived := archivedNow(stateDir); archived {
		return exitOK
	}
	if err := checkOwnership(stateDir, lease); err != nil {
		return ownershipError(e, err)
	}
	held := false
	folder, err := stateDir, error(nil)
	if at := r.folder(path, stateDir); at.replaced() {
		err = errStateFolderMoved
	} else {
		folder = at.own
	}
	if err == nil {
		_, err = saveHoldIn(folder, 0, nil, func(f *control.File) error {
			if !f.AwaitingUser {
				held = true
				f.AwaitingUser, f.Note, f.AwaitingOrigin = true, r.note(), nil
			}
			return nil
		})
	}
	if err != nil {
		e.errf("the configuration changed in a folder this loop's agent may write; nothing was run, and the hold could not be saved: %v", err)
		return exitFailed
	}
	if held {
		e.errf("%s", r.note())
		_ = state.Append(stateDir, state.Event{Loop: loop, Event: "control", Action: "await-user", Reason: configChangedReason})
		self := &config.Config{Loop: config.Loop{Name: loop, StateDir: stateDir}}
		awayForward(e.ctx, self, report.Event{Type: "await_user", Loop: loop, Text: r.note(), At: time.Now().UTC(), Data: map[string]any{"hold": configChangedReason}})
	}
	return exitSkipped
}

func guardChangedConfig(e env, cfg *config.Config, dryRun bool, lease *ownerLease) (int, bool) {
	if !dryRun {
		if err := settleSavedHold(e.ctx, cfg.Path(), cfg); err != nil {
			e.errf("nothing was run: %v", err)
			carryOutSavedStop(e, cfg)
			return exitFailed, true
		}
	}
	r, changed := configChanged(cfg)
	switch {
	case changed && dryRun:
		e.errf("%s", r.note())
		return exitSkipped, true
	case changed:
		loop, dir, _ := r.state(cfg.Path(), cfg)
		if !r.edited {
			r.loaded = cfg
		}
		return holdChangedConfig(e, r, cfg.Path(), loop, dir, lease), true
	case !dryRun:
		recordConfigLocation(e, cfg)
		if r == nil {
			if _, changed := configChanged(cfg); changed {
				return guardChangedConfig(e, cfg, dryRun, lease)
			}
		}
		forgetStateFolderNotice(cfg.Path())
		if err := lock.ControlUsable(cfg.Loop.StateDir); err != nil {
			e.errf("nothing was run: the loop's controls cannot be saved: %v. Move it away by hand", err)
			return exitFailed, true
		}
	}
	return exitOK, false
}

func refuseChangedConfig(e env, cfg *config.Config, command string) bool {
	if refuseUnsettledHold(e, cfg, command) {
		return true
	}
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
	if err := settleSavedHold(e.ctx, path, nil); err != nil {
		e.errf("nothing was run: %v", err)
		return exitFailed, true
	}
	loop, dir, _ := r.state(path, nil)
	if _, err := os.Stat(dir); dir != "" && errors.Is(err, os.ErrNotExist) {
		return 0, false
	}
	return holdChangedConfig(e, r, path, loop, dir, nil), true
}
