package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

const (
	heldNamesKept        = 32
	savedHoldUnreadIssue = "saved_hold_unreadable"
)

type heldLoop struct {
	loop                   string
	names, places, folders []string
}

func addNew(list []string, more ...string) []string {
	for _, s := range more {
		if s != "" && !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list[max(0, len(list)-heldNamesKept):]
}

func sharesOne(a, b []string) bool {
	return slices.ContainsFunc(a, func(s string) bool { return slices.Contains(b, s) })
}

func folderPlaces(dir string) []string {
	if dir == "" {
		return nil
	}
	if !folderInPlace(dir) {
		return []string{filepath.Clean(dir)}
	}
	id, _ := placeOf(dir)
	return addNew(nil, id, dir)
}

func leadsToFolder(dir, folder string) bool {
	if dir == "" || folder == "" {
		return false
	}
	if filepath.Clean(dir) == filepath.Clean(folder) {
		return true
	}
	at, err := canonicalFuturePath(dir)
	return err == nil && isSameFolder(at, folder)
}

func heldLoopIn(path, loop, folder string) heldLoop {
	l := heldLoop{loop: loop, folders: folderPlaces(folder)}
	id, _ := placeOf(path)
	l.places = addNew(nil, id)
	if folder != "" && folderInPlace(folder) {
		id, _ := placeOf(folder)
		l.places = addNew(l.places, id)
	}
	also := func(name string, dirs ...string) {
		if name != loop && slices.ContainsFunc(dirs, func(dir string) bool { return leadsToFolder(dir, folder) }) {
			l.names = addNew(l.names, name)
		}
	}
	if entry, ok := registeredEntry(path); ok {
		also(entry.Loop, entry.StateDir)
	}
	if r := loadConfigRecord(path); r != nil && !r.unreadable {
		also(r.Loop, r.StateFolder, r.StateDir)
	}
	if name, dir, _, err := config.MainFile(path); err == nil {
		also(name, dir)
	}
	return l
}

func heldLoopAt(path string, cfg *config.Config) heldLoop {
	loop, folder := heldLoopName(path, cfg), ownFolderNow(path, cfg)
	if folder != "" {
		return heldLoopIn(path, loop, folder)
	}
	r := loadConfigRecord(path)
	entry, registered := registeredEntry(path)
	switch {
	case cfg != nil:
		folder = cfg.Loop.StateDir
	case r != nil && !r.unreadable && r.StateFolder != "":
		folder = r.StateFolder
	case r != nil && !r.unreadable && r.StateDir != "":
		folder = r.StateDir
	case registered:
		folder = entry.StateDir
	default:
		_, folder, _, _ = config.MainFile(path)
	}
	return heldLoopIn(path, loop, folder)
}

func (h *savedHold) holds(l heldLoop) {
	h.Loop, h.Names, h.Places, h.Folders = l.loop, l.names, l.places, l.folders
}

func (h *savedHold) alsoHolds(add savedHold) {
	names := addNew(h.Names, append([]string{h.Loop}, add.Names...)...)
	if add.Loop != "" {
		h.Loop = add.Loop
	}
	h.Names = slices.DeleteFunc(names, func(name string) bool { return name == h.Loop })
	h.Places, h.Folders = addNew(h.Places, add.Places...), addNew(h.Folders, add.Folders...)
}

func (h *savedHold) isForAnother(loop string, names, folders []string) bool {
	if loop == "" || len(folders) == 0 || len(h.Folders) == 0 || h.named(loop) || slices.ContainsFunc(names, h.named) {
		return false
	}
	return !sharesOne(h.Folders, folders)
}

func wasThereAt(at time.Time, path, folder string) bool {
	files := []string{path}
	if folder != "" {
		files = append(files, folder, filepath.Join(folder, control.FileName), filepath.Join(folder, state.FileName), filepath.Join(folder, "runs.jsonl"))
	}
	return slices.ContainsFunc(files, func(file string) bool {
		_, changed := placeOf(file)
		return !changed.IsZero() && changed.Before(at)
	})
}

type heldForAnother struct {
	path, loop string
	found      []foundHold
}

func (e heldForAnother) Error() string {
	f := e.found[0]
	return fmt.Sprintf("a %s is saved for %s (%s), and this configuration, %s, named that loop then. It names %s now, so nothing starts from it. To let %s run from here: %s resume -c %s. That leaves %s held", f.words(), f.Loop, f.file, e.path, e.loop, e.loop, initCommandPrefix(), commandQuote(e.path), f.Loop)
}

func asHeldForAnother(err error) (heldForAnother, bool) {
	var other heldForAnother
	ok := errors.As(err, &other)
	return other, ok
}

func (e heldForAnother) supervisedHere() bool {
	return slices.ContainsFunc(e.found, func(f foundHold) bool { return slices.ContainsFunc(f.Folders, supervisedBy) })
}

func staysHeldText(path string, kept []foundHold) string {
	text := ""
	for _, f := range kept {
		text += fmt.Sprintf(" The %s saved for %s stays: that loop starts nothing until it is resumed. When %s is its configuration again, run: %s resume -c %s.", f.words(), f.Loop, path, initCommandPrefix(), commandQuote(path))
	}
	return text
}

func staysHeldAt(path string, cfg *config.Config) (stays, short string) {
	found, _, err := holdsFor(path, cfg)
	if err != nil {
		return "", ""
	}
	kept := slices.DeleteFunc(found, func(f foundHold) bool { return !f.other })
	for _, f := range kept {
		short += fmt.Sprintf(" The %s saved for %s stays: that loop starts nothing until it is resumed, with looptender resume -c CONFIG on the computer.", f.words(), f.Loop)
	}
	return staysHeldText(path, kept), short
}

func withSavedHold(path string, cfg *config.Config, ctl control.File) control.File {
	held := ctl
	if overlaySavedHoldAt(path, cfg)(&held) != nil {
		return ctl
	}
	return held
}

func unreadHoldShort(file string) string {
	return "A saved stop or pause that may be for this loop cannot be read (" + filepath.Base(file) + "), so nothing starts. Run looptender status -c CONFIG on the computer: it names the file and prints the command that ends this."
}

type unreadHold struct{ text, short string }

func holdIsForLoopNamedNow(path string, cfg *config.Config, cmd string) string {
	entry, ok := registeredEntry(path)
	if !ok || entry.Loop == cfg.Loop.Name || leadsToFolder(cfg.Loop.StateDir, entry.StateDir) {
		return ""
	}
	return fmt.Sprintf("%s names %s now, so this %s is for %s. The loop registered for that file, %s, is not held by it. To %s that one: %s client %s --id %s", path, cfg.Loop.Name, cmd, cfg.Loop.Name, entry.Loop, cmd, initCommandPrefix(), cmd, entry.ID)
}

func entryHoldLoop(entry registry.Entry) *config.Config {
	cfg, err := config.Load(entry.ConfigPath)
	if err == nil && (cfg.Loop.Name == entry.Loop || leadsToFolder(cfg.Loop.StateDir, entry.StateDir)) {
		return cfg
	}
	return config.NotLoaded(entry.ConfigPath, entry.Loop, entry.StateDir)
}
