package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

const (
	linkedStateFolder  = "The configuration, %s, is a link to the file of another loop, %s. The state folder of this loop, %s, is used: %s. Put its own file back before resuming it."
	linkedWithoutState = "the configuration, %s, is a link to the file of another loop, %s, and the state folder of this loop, %s, is not in its place or not known. Nothing was written there. Put its own file and its state folder back.\nThen, if the loop is held:\n  %s resume -c %s"
	linkedHeldText     = "a %s is saved for %s (%s), and the configuration of %s, %s, is a link to the file of another loop, %s. Nothing starts from it. Put its own file back, then resume it"
	linkedHoldEnds     = "The configuration of this loop, %s, is a link to the file of another loop, %s. To end this for this loop, put its own file back, then run: %s resume -c %s"
	linkedHoldShort    = "Its configuration file is a link to the file of another loop, %s. Put its own file back, then resume it with looptender resume -c CONFIG on the computer."
	registeredOnlyText = "Only the loop registry names this loop's state folder now, so the %s is also saved outside it, in %s. The next check moves it into the folder the configuration names once that loads."
	registeredOnlyLost = "the %s could not be saved outside the loop's state folder as well: %v. Only the loop registry names that folder now. If the configuration names another one once it loads, the loop is not held there: run this again then"
	registeredApart    = "The configuration cannot be loaded, and it names another state folder, %s, than the loop registry, %s, so nothing is saved in either."
)

type otherLoopsFile struct {
	loop, dir, target, other string
	record                   *configRecord
}

func asNamed(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	at, rest := abs, ""
	for len(ownLinks(at)) > 0 {
		parent := filepath.Dir(at)
		if parent == at {
			return abs
		}
		at, rest = parent, filepath.Join(filepath.Base(at), rest)
	}
	real, err := canonicalFuturePath(at)
	if err != nil {
		return abs
	}
	return filepath.Join(real, rest)
}

func namedPaths(path string) []string {
	names := []string{asNamed(path)}
	if parent, err := canonicalFuturePath(filepath.Dir(names[0])); err == nil {
		if name := filepath.Join(parent, filepath.Base(path)); name != names[0] {
			names = append(names, name)
		}
	}
	return names
}

func registeredEntries() []registry.Entry {
	reg, err := registryDirectory("")
	if err != nil {
		return nil
	}
	entries, err := registry.Load(reg)
	if err != nil {
		return nil
	}
	return entries.Entries
}

func besideItsFolder(path string) string {
	names := namedPaths(path)
	return names[len(names)-1]
}

func entryAt(entries []registry.Entry, path, target string) (registry.Entry, bool) {
	i := slices.IndexFunc(entries, func(e registry.Entry) bool { return isSameFolder(e.ConfigPath, path) })
	if name := besideItsFolder(path); i < 0 && name != target {
		i = slices.IndexFunc(entries, func(e registry.Entry) bool { return besideItsFolder(e.ConfigPath) == name })
	}
	if i < 0 {
		return registry.Entry{}, false
	}
	return entries[i], true
}

func recordAt(path string) *configRecord {
	file := configRecordFile(path)
	if file == "" {
		return nil
	}
	r, err := readConfigRecord(file)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return &configRecord{unreadable: true, Files: []recordedFile{{Role: configFileRole, Path: path}}}
	}
	return r
}

type knownLoop struct {
	id, loop, dir string
	record        *configRecord
}

func knownAt(entries []registry.Entry, path, target string) (knownLoop, bool) {
	r := recordAt(path)
	if entry, ok := entryAt(entries, path, target); ok {
		return knownLoop{entry.ID, entry.Loop, entry.StateDir, r}, true
	}
	switch {
	case r == nil || r.unreadable:
		return knownLoop{}, false
	case r.StateFolder != "":
		return knownLoop{"", r.Loop, r.StateFolder, r}, true
	}
	return knownLoop{"", r.Loop, r.StateDir, r}, true
}

func linkedToAnother(path string) (otherLoopsFile, bool) {
	if path == "" {
		return otherLoopsFile{}, false
	}
	target, err := canonicalFuturePath(path)
	if err != nil {
		return otherLoopsFile{}, false
	}
	names := slices.DeleteFunc(namedPaths(path), func(name string) bool { return isSameFolder(name, target) })
	if len(names) == 0 {
		return otherLoopsFile{}, false
	}
	entries := registeredEntries()
	for _, name := range names {
		own, known := knownAt(entries, name, target)
		if !known {
			continue
		}
		others := slices.DeleteFunc(slices.Clone(entries), func(e registry.Entry) bool { return e.ID == own.id })
		if other, known := knownAt(others, target, ""); known && !samePath(own.dir, other.dir) {
			return otherLoopsFile{loop: own.loop, dir: own.dir, target: target, other: other.loop, record: own.record}, true
		}
	}
	return otherLoopsFile{}, false
}

func (l otherLoopsFile) state(path string) (*config.Config, string) {
	if !folderInPlace(l.dir) {
		return nil, ""
	}
	return config.NotLoaded(path, l.loop, l.dir), fmt.Sprintf(linkedStateFolder, path, l.other, l.loop, l.dir)
}

func (l otherLoopsFile) holdEnds(path string) string {
	return fmt.Sprintf(linkedHoldEnds, path, l.other, initCommandPrefix(), commandQuote(path))
}

func (l otherLoopsFile) lost(path string) string {
	if folderInPlace(l.dir) {
		return ""
	}
	return fmt.Sprintf(linkedWithoutState, path, l.other, l.loop, initCommandPrefix(), commandQuote(path))
}

func onlyRegistered(cfg *config.Config) bool {
	if cfg == nil || cfg.IsLoaded() {
		return false
	}
	if r := loadConfigRecord(cfg.Path()); r != nil && !r.unreadable {
		return false
	}
	if _, linked := linkedToAnother(cfg.Path()); linked {
		return true
	}
	_, _, _, err := config.MainFile(cfg.Path())
	return err != nil
}

func registeredApartFrom(cfg *config.Config) (string, bool) {
	if cfg.IsLoaded() || onlyRegistered(cfg) {
		return "", false
	}
	if r := loadConfigRecord(cfg.Path()); r != nil && !r.unreadable {
		return "", false
	}
	entry, ok := registeredEntry(cfg.Path())
	return entry.StateDir, ok && !samePath(entry.StateDir, cfg.Loop.StateDir)
}

const stopLocalSaved = "Stop saved in the loop's local control record, and nothing more is sent. looptender does not end a running turn of this loop: end it where it runs."

func savedOutsideToo(r clientHoldReport) string {
	if r.alsoIn == "" {
		return ""
	}
	return " Only the loop registry names its state folder now, so this is also saved outside that folder. The next check moves it into the folder the configuration names once that loads."
}
