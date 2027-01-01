package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/telegram"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	savedHoldUnreadIssue = "saved_hold_unreadable"
	resumeUnnotedIssue   = "resume_not_noted"
	holdNotesName        = "saved-holds.json"
)

var errNotesTooLarge = errors.New("it would be too large to be read again: move files that are no longer needed out of saved-holds in your user state directory")

type heldPlaces struct {
	Configs []string `json:"configs,omitempty"`
	Folders []string `json:"folders,omitempty"`
	Files   []string `json:"files,omitempty"`
}

type heldLoop struct {
	Loop  string   `json:"loop,omitempty"`
	Names []string `json:"names,omitempty"`
	heldPlaces
}

type exemptLoop struct {
	Config string `json:"config"`
	Folder string `json:"folder"`
	File   string `json:"file"`
}

type loopHere struct {
	loop, config, folder   string
	configFile, folderFile string
}

type holdNotes struct {
	Version int      `json:"version"`
	Folder  string   `json:"folder"`
	File    string   `json:"file"`
	Resumed []string `json:"resumed,omitempty"`
}

func addNew(list []string, more ...string) []string {
	for _, s := range more {
		if s != "" && !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list
}

func sharesOne(a, b []string) bool {
	return slices.ContainsFunc(a, func(s string) bool { return slices.Contains(b, s) })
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
	l := heldLoop{Loop: loop}
	key, _ := savedHoldKey(path)
	l.Configs = addNew(nil, key)
	_, linked := linkedToAnother(path)
	if !linked {
		l.Files = addNew(nil, fileIdentity(path))
	}
	if folder != "" {
		at, _ := canonicalFuturePath(folder)
		l.Folders = addNew(nil, filepath.Clean(folder), at)
		if folderInPlace(folder) {
			l.Files = addNew(l.Files, fileIdentity(folder))
		}
	}
	also := func(name string, dirs ...string) {
		if name != "" && name != loop && slices.ContainsFunc(dirs, func(dir string) bool { return leadsToFolder(dir, folder) }) {
			l.Names = addNew(l.Names, name)
		}
	}
	if entry, ok := registeredEntry(path); ok {
		also(entry.Loop, entry.StateDir)
	}
	if r := loadConfigRecord(path); r != nil && !r.unreadable {
		also(r.Loop, r.StateFolder, r.StateDir)
		if r.MovedTo != "" {
			moved, _ := savedHoldKey(r.MovedTo)
			l.Configs = addNew(l.Configs, moved)
		}
	}
	if name, dir, _, err := config.MainFile(path); err == nil && !linked {
		also(name, dir)
	}
	return l
}

func heldLoopAt(path string, cfg *config.Config) heldLoop {
	if l, linked := linkedToAnother(path); linked {
		return heldLoopIn(path, l.loop, l.dir)
	}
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

func loopHereAt(path string, cfg *config.Config) loopHere {
	l := loopHere{loop: heldLoopName(path, cfg), folder: ownFolderNow(path, cfg), configFile: fileIdentity(path)}
	l.config, _ = savedHoldKey(path)
	if l.folder != "" {
		l.folderFile = fileIdentity(l.folder)
	}
	return l
}

func (h heldLoop) named(loop string) bool {
	return loop != "" && (h.Loop == loop || slices.Contains(h.Names, loop))
}

func (p heldPlaces) hasFolder(l loopHere) bool {
	return l.folder != "" && slices.Contains(p.Folders, l.folder) || l.folderFile != "" && slices.Contains(p.Files, l.folderFile)
}

func (p heldPlaces) isPlaceOf(l loopHere) bool {
	return p.hasFolder(l) || l.config != "" && slices.Contains(p.Configs, l.config) || l.configFile != "" && slices.Contains(p.Files, l.configFile)
}

func (h *savedHold) reaches(l loopHere) bool {
	return h.isPlaceOf(l) || h.named(l.loop) && !h.exempts(l)
}

func (h *savedHold) exempts(l loopHere) bool {
	return l.folder != "" && hasCreationTime(l.folderFile) && slices.Contains(h.Exempt, exemptLoop{l.config, l.folder, l.folderFile})
}

func (h *savedHold) isForAnother(l loopHere) bool {
	if l.loop == "" || l.folder == "" || h.hasFolder(l) {
		return false
	}
	return !h.named(l.loop) || slices.ContainsFunc(h.Exempt, func(e exemptLoop) bool { return e.Folder == l.folder || e.File == l.folderFile })
}

func (h heldLoop) withEarlier(holds []foundHold) heldLoop {
	all := h
	bothSeen := len(h.Files) == 2
	left := slices.Clone(holds)
	for {
		i := slices.IndexFunc(left, func(f foundHold) bool {
			return sharesOne(f.Files, all.Files) || !bothSeen && (sharesOne(f.Configs, all.Configs) || sharesOne(f.Folders, all.Folders))
		})
		if i < 0 {
			return all
		}
		all.Configs, all.Folders, all.Files = addNew(all.Configs, left[i].Configs...), addNew(all.Folders, left[i].Folders...), addNew(all.Files, left[i].Files...)
		all.Names = addNew(addNew(all.Names, left[i].Loop), left[i].Names...)
		left = slices.Delete(left, i, i+1)
	}
}

func exemptLoops(stopped heldLoop, holds []foundHold) []exemptLoop {
	if len(stopped.Files) < 2 {
		return nil
	}
	dir, err := registryDirectory("")
	if err != nil {
		return nil
	}
	entries, err := registry.Load(dir)
	if err != nil {
		return nil
	}
	places := stopped.withEarlier(holds)
	var exempt []exemptLoop
	for _, entry := range entries.Entries {
		if !stopped.named(entry.Loop) || !folderInPlace(entry.StateDir) {
			continue
		}
		cfg, err := config.Load(entry.ConfigPath)
		if err != nil || cfg.Loop.Name != entry.Loop {
			continue
		}
		l := loopHereAt(entry.ConfigPath, cfg)
		if _, err := os.ReadDir(entry.StateDir); err != nil || l.folder != entry.StateDir || l.config == "" || l.configFile == "" || !hasCreationTime(l.folderFile) || places.isPlaceOf(l) {
			continue
		}
		exempt = append(exempt, exemptLoop{l.config, l.folder, l.folderFile})
	}
	return exempt
}

func afterDisk(identity string) string {
	_, rest, _ := strings.Cut(identity, ":")
	return rest
}

func (n holdNotes) isFor(folder, file string) bool {
	switch {
	case file == "":
		return false
	case hasCreationTime(file):
		return n.File == file || n.Folder == folder && afterDisk(n.File) == afterDisk(file)
	}
	return n.File == file && n.Folder == folder
}

func readHoldNotes(folder string) holdNotes {
	if folder == "" {
		return holdNotes{}
	}
	raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(folder, holdNotesName), savedHoldLimit)
	if err != nil {
		return holdNotes{}
	}
	var n holdNotes
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	file := fileIdentity(folder)
	if d.Decode(&n) != nil || n.Version != 1 || !n.isFor(folder, file) {
		return holdNotes{}
	}
	return n
}

func noteResumed(folder string, resumed []string) error {
	file := fileIdentity(folder)
	if file == "" || !folderInPlace(folder) {
		return errStateFolderMoved
	}
	n := readHoldNotes(folder)
	n.Version, n.Folder, n.File = 1, folder, file
	n.Resumed = addNew(n.Resumed, resumed...)
	if holds, unread, err := everySavedHold(); err == nil && len(unread) == 0 {
		n.Resumed = slices.DeleteFunc(n.Resumed, func(id string) bool {
			return !slices.Contains(resumed, id) && !slices.ContainsFunc(holds, func(h foundHold) bool { return h.ID == id })
		})
	}
	raw, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if len(raw) >= savedHoldLimit {
		return errNotesTooLarge
	}
	return snapshot.WriteFileAtomic(filepath.Join(folder, holdNotesName), append(raw, '\n'), 0o600, true)
}

func holdsAResumeEnds(path string, cfg *config.Config) ([]foundHold, error) {
	found, err := holdsFor(path, cfg)
	if err != nil {
		return nil, errors.New(savedHoldUnreadable(path, err))
	}
	return slices.DeleteFunc(found, func(f foundHold) bool { return !f.settled && !f.other }), nil
}

func endHolds(path string, cfg *config.Config, found []foundHold) error {
	if len(found) == 0 {
		return nil
	}
	var ids []string
	for _, f := range found {
		ids = append(ids, f.ID)
	}
	folder := ownFolderNow(path, cfg)
	if folder == "" {
		return errStateFolderMoved
	}
	if err := noteResumed(folder, ids); err != nil {
		file := filepath.Join(folder, holdNotesName)
		way := fmt.Sprintf("%v. Make sure that looptender may write in that folder and that its disk has space", err)
		if at := blockedPlace(file, false); at != "" {
			way = at
		}
		return fmt.Errorf("the resume could not be written in %s, so nothing was changed and the loop stays held: %s. Then resume it again", file, way)
	}
	return nil
}

func startAfterSavedHolds(configPath string) error {
	holds, unread, err := everySavedHold()
	if err != nil || len(unread) > 0 || len(holds) == 0 {
		return nil
	}
	cfg, err := config.Load(configPath)
	if err != nil || !pathWithin(filepath.Dir(configPath), cfg.Loop.StateDir) {
		return nil
	}
	l := loopHereAt(configPath, cfg)
	var ids []string
	for _, h := range holds {
		if h.isPlaceOf(l) {
			return nil
		}
		if h.named(l.loop) {
			ids = append(ids, h.ID)
		}
	}
	if len(ids) == 0 || l.folder == "" {
		return nil
	}
	if err := os.MkdirAll(l.folder, 0o700); err != nil {
		return err
	}
	held, err := lock.AcquireNamed(l.folder, lock.Control)
	if err != nil {
		return err
	}
	defer held.Release()
	return noteResumed(l.folder, ids)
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
		text += endedHereToo(f, f.loop)
		if own := configurationOf(f, path); own != "" {
			text += fmt.Sprintf(" The %s saved for %s stays: that loop starts nothing until it is resumed: %s resume -c %s.", f.words(), f.Loop, initCommandPrefix(), commandQuote(own))
			continue
		}
		text += fmt.Sprintf(" The %s saved for %s stays: that loop starts nothing until it is resumed. When %s is its configuration again, run: %s resume -c %s.", f.words(), f.Loop, path, initCommandPrefix(), commandQuote(path))
	}
	return text
}

func endedHereToo(f foundHold, loop string) string {
	return fmt.Sprintf(" The %s saved for %s on %s held %s as well; this resume ends that for %s.", f.words(), f.shortName(), f.when(), telegram.RedactLoopName(loop), telegram.RedactLoopName(loop))
}

func configurationOf(f foundHold, path string) string {
	dir, err := registryDirectory("")
	if err != nil {
		return ""
	}
	entries, err := registry.Load(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries.Entries {
		if entry.Loop == f.Loop && !samePath(entry.ConfigPath, path) && slices.ContainsFunc(f.Folders, func(folder string) bool { return leadsToFolder(entry.StateDir, folder) }) {
			return entry.ConfigPath
		}
	}
	return ""
}

func resumeEndsText(path string, found []foundHold) (long, short string) {
	var kept []foundHold
	for _, f := range found {
		if f.other {
			kept = append(kept, f)
			short += endedHereToo(f, f.loop) + fmt.Sprintf(" The %s saved for %s stays: that loop starts nothing until it is resumed, with looptender resume -c CONFIG on the computer.", f.words(), f.Loop)
			continue
		}
		text := fmt.Sprintf(" This resume ends the %s saved for %s on %s.", f.words(), f.shortName(), f.when())
		if f.byName {
			text = fmt.Sprintf(" The %s saved for another loop named %s on %s no longer holds this one.", f.words(), f.shortName(), f.when())
		}
		long, short = long+text, short+text
	}
	return long + staysHeldText(path, kept), short
}

func resumeEndsAt(path string, cfg *config.Config) (long, short string) {
	found, err := holdsFor(path, cfg)
	if err != nil {
		return "", ""
	}
	return resumeEndsText(path, found)
}

func (h *savedHold) when() string { return h.At.UTC().Format(time.RFC3339) }

func (h *savedHold) shortName() string {
	if h.Loop == "" {
		return "a loop whose name was not known"
	}
	return telegram.RedactLoopName(h.Loop)
}

func (h *savedHold) described() string {
	name := h.Loop
	if name == "" {
		name = "a loop whose name was not known"
	}
	return fmt.Sprintf("%s, %s, on %s", name, h.Config, h.when())
}

func (f foundHold) because() string {
	switch {
	case f.byName:
		return ", and this loop has the same name"
	case !f.named(f.loop):
		return ", and this loop has the same state folder or configuration file"
	}
	return ""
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

type unreadHold struct {
	text, short string
	other       bool
}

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
	l, linked := linkedToAnother(entry.ConfigPath)
	cfg, err := config.Load(entry.ConfigPath)
	if !linked && err == nil && cfg.Loop.Name != entry.Loop && !leadsToFolder(cfg.Loop.StateDir, entry.StateDir) {
		now, own := telegram.RedactLoopName(cfg.Loop.Name), telegram.RedactLoopName(entry.Loop)
		say := func(file, resume string) string {
			return fmt.Sprintf("%s names %s now. To let %s run from it: %s. That leaves %s held. To run %s again, make the file its configuration again, then resume it.", file, now, now, resume, own, own)
		}
		return unreadHold{text: say(entry.ConfigPath, initCommandPrefix()+" resume -c "+commandQuote(entry.ConfigPath)), short: say("Its configuration file", "looptender resume -c CONFIG on the computer")}
	}
	const shown = 3
	var long, short string
	for i := len(found) - 1; i >= max(0, len(found)-shown); i-- {
		f := found[i]
		long += fmt.Sprintf("It is held by the %s saved for %s%s. ", f.words(), f.described(), f.because())
		short += fmt.Sprintf("It is held by the %s saved for %s on %s%s. ", f.words(), f.shortName(), f.when(), f.because())
	}
	if more := len(found) - shown; more > 0 {
		long, short = long+fmt.Sprintf("And by %d more. ", more), short+fmt.Sprintf("And by %d more. ", more)
	}
	if linked {
		return unreadHold{text: long + l.holdEnds(entry.ConfigPath) + ".", short: short + fmt.Sprintf(linkedHoldShort, telegram.RedactLoopName(l.other))}
	}
	if found[0].local {
		return unreadHold{text: long + localHoldEnds(entry.ConfigPath) + ".", short: short + "Its controls are a local control record, which resume does not change. Run looptender status -c CONFIG on the computer: it prints the commands that end this."}
	}
	return unreadHold{
		text:  long + "One resume here ends that: " + initCommandPrefix() + " resume -c " + commandQuote(entry.ConfigPath) + ".",
		short: short + "One resume here ends that.",
		other: !slices.ContainsFunc(found, func(f foundHold) bool { return !f.other }),
	}
}

func holdIsForLoopNamedNow(path string, cfg *config.Config, cmd string) string {
	entry, ok := registeredEntry(path)
	if !ok || entry.Loop == cfg.Loop.Name || leadsToFolder(cfg.Loop.StateDir, entry.StateDir) {
		return ""
	}
	return fmt.Sprintf("%s names %s now, so this %s is for %s. The loop registered for that file, %s, starts nothing from the file while it names %s, and once the file names %s again this %s holds it too, until one resume. To %s that one now: %s client %s --id %s", path, cfg.Loop.Name, cmd, cfg.Loop.Name, entry.Loop, cfg.Loop.Name, entry.Loop, cmd, cmd, initCommandPrefix(), cmd, entry.ID)
}

func entryHoldLoop(entry registry.Entry) *config.Config {
	cfg, err := config.Load(entry.ConfigPath)
	if err == nil && (cfg.Loop.Name == entry.Loop || leadsToFolder(cfg.Loop.StateDir, entry.StateDir)) {
		return cfg
	}
	return config.NotLoaded(entry.ConfigPath, entry.Loop, entry.StateDir)
}
