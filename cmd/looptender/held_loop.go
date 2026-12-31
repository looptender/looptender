package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	heldNamesKept        = 32
	separateLoopsKept    = 128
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

func firstChange(path, folder string) time.Time {
	files := []string{path}
	if folder != "" {
		files = append(files, folder, filepath.Join(folder, control.FileName), filepath.Join(folder, state.FileName), filepath.Join(folder, "runs.jsonl"))
	}
	var first time.Time
	for _, file := range files {
		if _, changed := placeOf(file); !changed.IsZero() && (first.IsZero() || changed.Before(first)) {
			first = changed
		}
	}
	return first
}

func surelyBefore(changed, at time.Time) bool {
	margin := 50 * time.Millisecond
	if changed.Nanosecond() == 0 {
		margin = 2 * time.Second
	}
	return !changed.IsZero() && changed.Add(margin).Before(at)
}

func (h *savedHold) mayBeACopy(path, folder string) bool {
	first := firstChange(path, folder)
	if h.cameAfter(first) {
		return false
	}
	return h.ResumedAt == nil || !first.IsZero() && first.Before(*h.ResumedAt)
}

func (h *savedHold) cameAfter(first time.Time) bool {
	return h.Since != nil && h.knowsFolder() && surelyBefore(first, *h.Since) && !time.Now().Before(*h.Since)
}

func (h *savedHold) isNewlyApart(key, loop, path, own string, places []string) bool {
	return h.Config != key && own != "" && len(places) > 0 && h.named(loop) && h.isLoopAt(places) == cannotTell && !h.reaches(key, loop, path, own, places) && h.cameAfter(firstChange(path, own))
}

func rememberApart(ctx context.Context, path string, cfg *config.Config, apart []string) {
	if len(apart) == 0 {
		return
	}
	l, err := holdSavedHolds(ctx, apart[0])
	if err != nil {
		return
	}
	defer l.Release()
	key, err := savedHoldKey(path)
	if err != nil {
		return
	}
	own, places := ownFolderNow(path, cfg), heldPlaces(path, cfg)
	for _, file := range apart {
		h, err := readSavedHold(file)
		if err != nil || h == nil || !h.isNewlyApart(key, heldLoopName(path, cfg), path, own, places) {
			continue
		}
		s := separateLoop{Config: key, Folder: own}
		s.ConfigPlace, _ = placeOf(path)
		s.FolderPlace, _ = placeOf(own)
		h.Separate = append(h.Separate, s)
		h.Separate = h.Separate[max(0, len(h.Separate)-separateLoopsKept):]
		_ = writeSavedHold(file, h)
	}
}

func (h *savedHold) knowsFolder() bool {
	return slices.ContainsFunc(h.Folders, func(at string) bool { return !filepath.IsAbs(at) && slices.Contains(h.Places, at) })
}

func (h *savedHold) resumedAt(now time.Time) {
	if now.Before(h.At) {
		now = h.At
	}
	h.ResumedAt = &now
}

type separateLoop struct {
	Config      string `json:"config,omitempty"`
	ConfigPlace string `json:"configPlace,omitempty"`
	Folder      string `json:"folder,omitempty"`
	FolderPlace string `json:"folderPlace,omitempty"`
}

func (s separateLoop) places() []string { return addNew(nil, s.ConfigPlace, s.FolderPlace) }

type answer int

const (
	cannotTell answer = iota
	isIt
	isNot
)

func (h *savedHold) isLoopAt(places []string) answer {
	var separate []string
	for _, s := range h.Separate {
		separate = append(separate, s.ConfigPlace, s.FolderPlace)
	}
	for _, same := range []func(a, b []string) bool{sharesOne, sharesNumber} {
		switch {
		case same(h.Resumed, places):
			return isNot
		case same(h.Places, places):
			return isIt
		case same(separate, places):
			return isNot
		}
	}
	return cannotTell
}

func (h *savedHold) wasResumedAt(places []string) bool {
	return sharesOne(h.Resumed, places) || !h.shares(places) && sharesNumber(h.Resumed, places)
}

func sharesNumber(a, b []string) bool {
	numbers := func(places []string) []string {
		var out []string
		for _, at := range places {
			if _, number, ok := strings.Cut(at, ":"); ok {
				out = append(out, number)
			}
		}
		return out
	}
	return sharesOne(numbers(a), numbers(b))
}

func isRegisteredHere(path, loop, own string) bool {
	entry, ok := registeredEntry(path)
	return ok && entry.Loop == loop && leadsToFolder(entry.StateDir, own)
}

func (h *savedHold) separateFrom(add savedHold, key string) []separateLoop {
	separate := slices.Clone(h.Separate)
	known := func(places []string) bool {
		return slices.ContainsFunc(separate, func(s separateLoop) bool { return sharesOne(s.places(), places) })
	}
	for _, place := range h.Resumed {
		if !known([]string{place}) {
			separate = append(separate, separateLoop{FolderPlace: place})
		}
	}
	if len(add.Places) == 0 {
		return separate
	}
	dir, err := registryDirectory("")
	if err != nil {
		return separate
	}
	entries, err := registry.Load(dir)
	if err != nil {
		return separate
	}
	for _, entry := range entries.Entries {
		if !add.named(entry.Loop) && !h.named(entry.Loop) || !folderInPlace(entry.StateDir) {
			continue
		}
		at, err := savedHoldKey(entry.ConfigPath)
		if err != nil || at == key {
			continue
		}
		s := separateLoop{Config: at, Folder: entry.StateDir}
		s.ConfigPlace, _ = placeOf(entry.ConfigPath)
		s.FolderPlace, _ = placeOf(entry.StateDir)
		if s.ConfigPlace == "" || s.FolderPlace == "" || known(s.places()) || sharesOne(s.places(), add.Places) || h.Config != "" && h.reaches(at, entry.Loop, entry.ConfigPath, entry.StateDir, s.places()) {
			continue
		}
		separate = append(separate, s)
	}
	return separate[max(0, len(separate)-separateLoopsKept):]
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

const blockedHoldsShort = "The folder saved-holds, where stops and pauses are saved outside the loops' own state folders, cannot be read, so nothing starts. Run looptender status -c CONFIG on the computer: it names what is in the way and prints the command that ends this."

func (u unreadHold) in(commands bool) string {
	text := u.short
	if commands {
		text = u.text
	}
	if text == "" {
		return ""
	}
	return " " + text
}

func whyHeld(entry registry.Entry, found []foundHold) unreadHold {
	if len(found) == 0 {
		return unreadHold{}
	}
	cfg, err := config.Load(entry.ConfigPath)
	if err == nil && cfg.Loop.Name != entry.Loop && !leadsToFolder(cfg.Loop.StateDir, entry.StateDir) {
		now, own := telegram.RedactLoopName(cfg.Loop.Name), telegram.RedactLoopName(entry.Loop)
		say := func(file, resume string) string {
			return fmt.Sprintf("%s names %s now. To let %s run from it: %s. That leaves %s held. To run %s again, make the file its configuration again, then resume it.", file, now, now, resume, own, own)
		}
		return unreadHold{say(entry.ConfigPath, initCommandPrefix()+" resume -c "+commandQuote(entry.ConfigPath)), say("Its configuration file", "looptender resume -c CONFIG on the computer")}
	}
	if !slices.ContainsFunc(found, func(f foundHold) bool { return f.unsure }) {
		return unreadHold{}
	}
	say := func(from string) string {
		return "It is held because a stop or pause was saved for a loop of the same name" + from + ", and looptender cannot tell whether this one is a copy of it. One resume here ends that."
	}
	return unreadHold{say(" at " + found[slices.IndexFunc(found, func(f foundHold) bool { return f.unsure })].Config), say(" on this computer")}
}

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
