package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	savedHoldLimit   = 1 << 20
	savedHoldVersion = 1
)

type savedHold struct {
	Version     int          `json:"version"`
	ID          string       `json:"id"`
	At          time.Time    `json:"at"`
	Config      string       `json:"config"`
	Stop        bool         `json:"stop,omitempty"`
	Paused      bool         `json:"paused,omitempty"`
	StopLanesAt *time.Time   `json:"stopLanesAt,omitempty"`
	DropQueued  bool         `json:"dropQueued,omitempty"`
	Note        string       `json:"note,omitempty"`
	Exempt      []exemptLoop `json:"exempt,omitempty"`
	heldLoop
}

type foundHold struct {
	*savedHold
	file    string
	loop    string
	settled bool
	other   bool
	byName  bool
	local   bool
}

type controlGates struct {
	known, stop, paused, local bool
	lanesAt                    *time.Time
}

func gatesIn(folder string) controlGates {
	if folder == "" {
		return controlGates{}
	}
	if raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(folder, control.FileName), control.LocalControlLimit); err == nil {
		if _, err := control.DecodeLocalControl(raw); err == nil {
			var wire []json.RawMessage
			var f control.File
			known := json.Unmarshal(raw, &wire) == nil && json.Unmarshal(wire[1], &f) == nil
			return controlGates{known: known, stop: f.Stop, paused: f.Paused, local: true}
		}
	}
	f, err := control.Load(folder)
	return controlGates{known: err == nil, stop: f.Stop, paused: f.Paused, lanesAt: f.StopLanesAt}
}

func (g controlGates) hold(h *savedHold) bool {
	return g.known && (g.stop || !h.Stop) && (g.paused || !h.Paused) && (g.local || !h.laneStopIsNewer(g.lanesAt))
}

func (h *savedHold) laneStopIsNewer(than *time.Time) bool {
	return h.StopLanesAt != nil && (than == nil || than.Before(*h.StopLanesAt))
}

func (h *savedHold) words() string {
	switch {
	case h.Stop && h.Paused:
		return "stop and pause"
	case h.Stop:
		return "stop"
	}
	return "pause"
}

func (h *savedHold) apply(f *control.File) {
	f.Stop, f.Paused = f.Stop || h.Stop, f.Paused || h.Paused
	if h.laneStopIsNewer(f.StopLanesAt) {
		f.StopLanesAt, f.StopLanesDropQueued = h.StopLanesAt, h.DropQueued
	}
	if h.Note != "" {
		f.Note = h.Note
	}
}

func savedHoldKey(path string) (string, error) {
	if _, linked := linkedToAnother(path); linked {
		names := namedPaths(path)
		return spelledOnDisk(names[len(names)-1]), nil
	}
	real, err := canonicalFuturePath(path)
	if err != nil {
		return "", err
	}
	return spelledOnDisk(real), nil
}

func savedHoldPrefix(path string) (string, error) {
	key, err := savedHoldKey(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:]) + "-", nil
}

func readSavedHold(file string) (*savedHold, error) {
	raw, _, err := textfile.ReadRegularNoFollow(file, savedHoldLimit)
	if err != nil {
		return nil, err
	}
	var h savedHold
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&h) != nil || h.Version != savedHoldVersion || h.ID == "" || !h.Stop && !h.Paused {
		return nil, errors.New("it does not hold a saved stop or pause")
	}
	return &h, nil
}

func leadsNowhere(path string) string {
	for {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			if _, err := os.Stat(path); err != nil {
				return path
			}
			return ""
		}
		parent := filepath.Dir(path)
		if parent == path {
			return ""
		}
		path = parent
	}
}

type unreadableHold struct {
	file string
	err  error
}

func (u unreadableHold) Error() string { return u.err.Error() }

func (u unreadableHold) Unwrap() error { return u.err }

func everySavedHold() (holds []foundHold, unread []unreadableHold, err error) {
	dir, err := userdir.State("saved-holds")
	if err != nil {
		return nil, nil, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) && leadsNowhere(dir) == "" {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, unreadableHold{dir, err}
	}
	for _, entry := range entries {
		at := filepath.Join(dir, entry.Name())
		if filepath.Ext(at) != ".json" {
			continue
		}
		h, err := readSavedHold(at)
		if err != nil {
			if _, gone := snapshot.Lstat(at); !errors.Is(gone, os.ErrNotExist) {
				unread = append(unread, unreadableHold{at, err})
			}
			continue
		}
		holds = append(holds, foundHold{savedHold: h, file: at})
	}
	slices.SortStableFunc(holds, func(a, b foundHold) int { return a.At.Compare(b.At) })
	return holds, unread, nil
}

func holdsFor(path string, cfg *config.Config) ([]foundHold, error) {
	holds, unread, err := everySavedHold()
	if err != nil {
		return nil, err
	}
	if len(unread) > 0 {
		return nil, unread[0]
	}
	if len(holds) == 0 {
		return nil, nil
	}
	l := loopHereAt(path, cfg)
	notes, has := readHoldNotes(l.folder), gatesIn(l.folder)
	var found []foundHold
	for _, h := range holds {
		if !h.reaches(l) || slices.Contains(notes.Resumed, h.ID) {
			continue
		}
		h.loop, h.byName = l.loop, !h.isPlaceOf(l)
		h.settled = has.hold(h.savedHold)
		h.local = has.local
		h.other = h.isForAnother(l)
		found = append(found, h)
	}
	return found, nil
}

func heldLoopName(path string, cfg *config.Config) string {
	if l, linked := linkedToAnother(path); linked {
		return l.loop
	}
	if cfg != nil && cfg.Loop.Name != "" {
		return cfg.Loop.Name
	}
	if r := loadConfigRecord(path); r != nil && !r.unreadable && r.Loop != "" {
		return r.Loop
	}
	if entry, ok := registeredEntry(path); ok {
		return entry.Loop
	}
	name, _, _, _ := config.MainFile(path)
	return name
}

func blockedPlace(path string, folder bool) string {
	aside := "mv " + commandQuote(path) + " " + commandQuote(path+".aside")
	open := "chmod 700 " + commandQuote(path)
	if !folder {
		open = "chmod 600 " + commandQuote(path)
	}
	if runtime.GOOS == "windows" {
		aside = "move " + commandQuote(path) + " " + commandQuote(path+".aside")
		open = "icacls " + commandQuote(path) + " /reset"
	}
	lost := leadsNowhere(path)
	if to, _ := os.Readlink(lost); folder && to != "" {
		return fmt.Sprintf("%s leads to %s, which cannot be reached. Put that back, for example by connecting its disk. The stops and pauses saved there count again then", lost, to)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ""
	}
	want := "a file"
	if folder {
		want = "a folder"
		if at, err := os.Stat(path); err == nil {
			info = at
		}
	}
	if info.IsDir() != folder || !folder && !info.Mode().IsRegular() {
		frees := map[bool]string{true: " A loop that a stop or pause in it held may then run."}[folder]
		return fmt.Sprintf("%s is %s, not %s.%s Look at it, then move it away: %s", path, kindOfPlace(info), want, frees, aside)
	}
	if folder {
		_, err = os.ReadDir(path)
	} else {
		var f *os.File
		if f, err = os.OpenFile(path, os.O_RDWR, 0); err == nil {
			f.Close()
		}
	}
	if err == nil {
		return ""
	}
	if errors.Is(err, syscall.EPERM) {
		open = map[string]string{"linux": "chattr -i "}[runtime.GOOS] + commandQuote(path)
		if runtime.GOOS != "linux" {
			open = "chflags nouchg " + commandQuote(path)
		}
	}
	return fmt.Sprintf("%s cannot be opened (%v). To allow it again: %s", path, errors.Unwrap(err), open)
}

func kindOfPlace(info os.FileInfo) string {
	switch mode := info.Mode(); {
	case mode.IsDir():
		return "a folder"
	case mode.IsRegular():
		return "a file"
	case mode&os.ModeSymlink != 0:
		return "a link"
	case mode&os.ModeNamedPipe != 0:
		return "a pipe"
	}
	return "neither a file nor a folder"
}

func savedHoldsBlocked() string {
	dir, err := userdir.State("saved-holds")
	if err != nil {
		return ""
	}
	return blockedPlace(dir, true)
}

func savedHoldsError(err error) error {
	if at := savedHoldsBlocked(); err != nil && at != "" {
		return errors.New(at)
	}
	return err
}

func controlsError(dir string, err error) error {
	if at := blockedPlace(filepath.Join(dir, lock.Control+".lock"), false); err != nil && at != "" {
		return errors.New(at)
	}
	if errors.Is(err, lock.ErrHeld) {
		return fmt.Errorf("another process keeps %s locked, and the next check tries again", filepath.Join(dir, lock.Control+".lock"))
	}
	return err
}

func randomName(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func saveHoldForLater(path string, add savedHold) (*savedHold, string, error) {
	prefix, err := savedHoldPrefix(path)
	if err != nil {
		return nil, "", err
	}
	if add.Config, err = savedHoldKey(path); err != nil {
		return nil, "", err
	}
	if add.ID, err = randomName(16); err != nil {
		return nil, "", err
	}
	file, err := userdir.State("saved-holds", prefix+add.ID+".json")
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, file, savedHoldsError(err)
	}
	holds, unread, err := everySavedHold()
	if err != nil {
		return nil, file, savedHoldsError(err)
	}
	add.Version, add.At = savedHoldVersion, time.Now().UTC()
	if add.Loop == "" {
		add.Names = add.withEarlier(holds).Names
	}
	if len(unread) == 0 {
		add.Exempt = exemptLoops(add.heldLoop, holds)
	}
	replaced := slices.DeleteFunc(unread, func(u unreadableHold) bool { return !strings.HasPrefix(filepath.Base(u.file), prefix) })
	add.Stop = add.Stop || len(replaced) > 0
	raw, err := json.Marshal(add)
	if err == nil && len(raw) >= savedHoldLimit {
		add.Exempt = nil
		raw, err = json.Marshal(add)
	}
	if err != nil {
		return nil, file, err
	}
	if err := snapshot.WriteFileAtomic(file, append(raw, '\n'), 0o600, true); err != nil {
		return nil, file, savedHoldsError(err)
	}
	for _, u := range replaced {
		aside, err := randomName(4)
		if err == nil {
			err = os.Rename(u.file, u.file+".unreadable-"+aside)
		}
		if err != nil {
			return &add, file, fmt.Errorf("the hold is saved, but an earlier file that cannot be read is still in its place: %w", err)
		}
	}
	return &add, file, nil
}

func replaceUnreadableHolds(path string, cfg *config.Config) error {
	_, unread, err := everySavedHold()
	prefix, prefixErr := savedHoldPrefix(path)
	if err != nil || prefixErr != nil || !slices.ContainsFunc(unread, func(u unreadableHold) bool { return strings.HasPrefix(filepath.Base(u.file), prefix) }) {
		return nil
	}
	_, _, err = saveHoldForLater(path, savedHold{Stop: true, heldLoop: heldLoopAt(path, cfg)})
	return err
}

func savedHoldUnreadable(path string, err error) string {
	if at := savedHoldsBlocked(); at != "" {
		return "the stops and pauses saved outside the loops' own state folders cannot be read, and nothing starts until they can: " + at
	}
	var u unreadableHold
	if !errors.As(err, &u) {
		return fmt.Sprintf("the stops and pauses saved outside the loops' own state folders cannot be read, and nothing starts until they can: %v", err)
	}
	if prefix, err := savedHoldPrefix(path); err == nil && strings.HasPrefix(filepath.Base(u.file), prefix) {
		return fmt.Sprintf("the stop or pause saved for this loop outside its state folder cannot be read: %s (%v). Nothing starts while the file is there. Run %s stop -c %s to save a stop again.%s Or move the file away if this loop should run: any other loop it held may then run too", u.file, u.err, initCommandPrefix(), commandQuote(path), stopsAnotherToo(path))
	}
	if entry, ok := registeredForHold(u.file); ok {
		return fmt.Sprintf("the stop or pause saved for %s outside its state folder cannot be read, and it may be for this loop too: %s (%v). Nothing starts while the file is there. Save a stop for %s again, which also moves the file aside: %s stop -c %s.%s", entry.Loop, u.file, u.err, entry.Loop, initCommandPrefix(), commandQuote(entry.ConfigPath), stopsAnotherToo(entry.ConfigPath))
	}
	return fmt.Sprintf("a stop or pause saved outside a loop's state folder cannot be read, and it may be for this loop: %s (%v). Nothing starts while the file is there. Moving it away ends the stop or pause it held, for every loop, and a loop it held may then run: look at it first, and stop the loop it was for again. Then: %s", u.file, u.err, moveAsideCommand(u.file))
}

func stopsAnotherToo(path string) string {
	if _, linked := linkedToAnother(path); linked {
		return ""
	}
	entry, ok := registeredEntry(path)
	if !ok {
		return ""
	}
	cfg, err := config.Load(path)
	if err != nil || cfg.Loop.Name == entry.Loop || leadsToFolder(cfg.Loop.StateDir, entry.StateDir) {
		return ""
	}
	return fmt.Sprintf(" %s names %s now, so that command stops %s, and holds %s once the file names it again.", path, cfg.Loop.Name, cfg.Loop.Name, entry.Loop)
}

func moveAsideCommand(file string) string {
	return map[bool]string{true: "move ", false: "mv "}[runtime.GOOS == "windows"] + commandQuote(file) + " " + commandQuote(file+".aside")
}

func registeredForHold(file string) (registry.Entry, bool) {
	dir, err := registryDirectory("")
	if err != nil {
		return registry.Entry{}, false
	}
	entries, err := registry.Load(dir)
	if err != nil {
		return registry.Entry{}, false
	}
	i := slices.IndexFunc(entries.Entries, func(entry registry.Entry) bool {
		prefix, err := savedHoldPrefix(entry.ConfigPath)
		return err == nil && strings.HasPrefix(filepath.Base(file), prefix)
	})
	if i < 0 {
		return registry.Entry{}, false
	}
	return entries.Entries[i], true
}

func ownFolderNow(path string, cfg *config.Config) string {
	if _, linked := linkedToAnother(path); linked {
		return ""
	}
	r := loadConfigRecord(path)
	var dir string
	switch {
	case r != nil:
		_, dir, _ = r.state(path, cfg)
	case cfg != nil:
		dir = cfg.Loop.StateDir
	}
	if dir == "" {
		return ""
	}
	f := r.folder(path, dir)
	if f.replaced() {
		return ""
	}
	return f.own
}

func settleSavedHold(ctx context.Context, path string, cfg *config.Config) error {
	found, err := holdsFor(path, cfg)
	if err != nil {
		return errors.New(savedHoldUnreadable(path, err))
	}
	if l, linked := linkedToAnother(path); linked {
		i := slices.IndexFunc(found, func(f foundHold) bool { return !f.settled })
		if i < 0 {
			return nil
		}
		f := found[i]
		return fmt.Errorf(linkedHeldText, f.words(), cmp.Or(f.Loop, l.loop), f.file, l.loop, path, l.other)
	}
	own := ownFolderNow(path, cfg)
	if len(found) == 0 || own == "" {
		return nil
	}
	var others []foundHold
	for _, f := range found {
		if f.other {
			others = append(others, f)
			continue
		}
		if f.settled {
			continue
		}
		if err := moveHoldIntoControls(ctx, path, own, cfg, f.savedHold); err != nil {
			return fmt.Errorf("the saved %s could not be moved into the loop's controls, so nothing starts: %w", f.words(), controlsError(own, err))
		}
	}
	if len(others) > 0 {
		return heldForAnother{path, others[0].loop, others}
	}
	return nil
}

func overlaySavedHold(cfg *config.Config) func(*control.File) error {
	return overlaySavedHoldAt(cfg.Path(), cfg)
}

func savedHoldForAStop(cfg *config.Config) func(*control.File) error {
	overlay := overlaySavedHold(cfg)
	return func(f *control.File) error {
		err := overlay(f)
		if _, other := asHeldForAnother(err); other {
			return nil
		}
		return err
	}
}

func overlaySavedHoldAt(path string, cfg *config.Config) func(*control.File) error {
	return func(f *control.File) error {
		found, err := holdsFor(path, cfg)
		if err != nil {
			return errors.New(savedHoldUnreadable(path, err))
		}
		if others := slices.DeleteFunc(slices.Clone(found), func(h foundHold) bool { return !h.other }); len(others) > 0 {
			return heldForAnother{path, others[0].loop, others}
		}
		for _, h := range found {
			if !h.settled {
				h.apply(f)
			}
		}
		return nil
	}
}

func overlayPeerSavedHold(path string, cfg *config.Config, f *control.File) error {
	return overlaySavedHoldAt(path, cfg)(f)
}

func stopIsSaved(cfg *config.Config) bool {
	f, err := control.Load(cfg.Loop.StateDir)
	if err == nil && f.Stop {
		return true
	}
	var held control.File
	return overlaySavedHold(cfg)(&held) == nil && held.Stop
}

func carryOutSavedStop(e env, cfg *config.Config) {
	if stopIsSaved(cfg) {
		_, _ = stopNow(e.ctx, cfg, 0, "")
	}
}

var errHoldResumed = errors.New("a resume ended this hold")

func moveHoldIntoControls(ctx context.Context, path, own string, cfg *config.Config, h *savedHold) error {
	resumed := func() bool { return slices.Contains(readHoldNotes(own).Resumed, h.ID) }
	registered, _ := registeredEntry(path)
	at := config.NotLoaded(path, "", own)
	local := false
	for _, gate := range []string{"stop", "paused"} {
		if gate == "stop" && !h.Stop || gate == "paused" && !h.Paused {
			continue
		}
		req, ok := configuredLocalHold(at, gate, registered)
		if !ok {
			break
		}
		local = true
		if req.check == nil {
			return errors.New("its controls are a local control record that cannot be read or was made for another configuration")
		}
		matches := req.check
		req.check = func(o control.LocalOwner) bool { return matches(o) && !resumed() }
		if err := saveLocalHold(ctx, req, nil); err != nil {
			if resumed() {
				return nil
			}
			return err
		}
	}
	if local {
		return nil
	}
	f, err := updateHoldFromAnnotated(own, map[bool]string{true: "stop", false: "pause"}[h.Stop], "", func(f *control.File) error {
		if resumed() {
			return errHoldResumed
		}
		h.apply(f)
		return nil
	}, nil)
	if errors.Is(err, errHoldResumed) {
		return nil
	}
	if err != nil && !errors.Is(err, errControlHistory) {
		return err
	}
	if cfg != nil && folderInPlace(own) {
		_ = state.Append(own, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: map[bool]string{true: "stop", false: "pause"}[h.Stop], Reason: f.Summary()})
	}
	return nil
}

func refuseUnsettledHold(e env, cfg *config.Config, command string) bool {
	err := settleSavedHold(e.ctx, cfg.Path(), cfg)
	if other, ok := asHeldForAnother(err); ok && command == "resume" {
		if other.supervisedHere() {
			e.errf("resume refused: %s Nothing was changed.", panelSupervisedSession)
			return true
		}
		return false
	}
	if err != nil {
		e.errf("%s refused: %v", command, err)
	}
	return err != nil
}

func savedHoldNotes(path string, cfg *config.Config) ([]string, error) {
	found, err := holdsFor(path, cfg)
	if err != nil {
		return nil, errors.New(savedHoldUnreadable(path, err))
	}
	if len(found) == 0 {
		return nil, nil
	}
	f := found[len(found)-1]
	earlier := ""
	if n := len(found) - 1; n > 0 {
		all := savedHold{}
		for _, h := range found[:n] {
			all.Stop, all.Paused = all.Stop || h.Stop, all.Paused || h.Paused
		}
		earlier = fmt.Sprintf(", and %d earlier (%s)", n, all.words())
	}
	end := "To end it for this loop: "
	if earlier != "" {
		end = "To end them for this loop: "
	}
	end += initCommandPrefix() + " resume -c " + commandQuote(path)
	if f.local {
		end = localHoldEnds(path)
	}
	if l, linked := linkedToAnother(path); linked {
		return []string{fmt.Sprintf("a %s is saved for %s (%s)%s%s. %s", f.words(), f.described(), f.file, f.because(), earlier, l.holdEnds(path))}, nil
	}
	switch {
	case f.other:
		return []string{heldForAnother{path, f.loop, []foundHold{f}}.Error() + strings.Replace(earlier, ", and", ". It is held by", 1) + map[bool]string{true: ". " + localHoldEnds(path)}[f.local]}, nil
	case f.settled:
		return []string{fmt.Sprintf("the %s in this loop's controls was saved for %s (%s)%s%s. %s", f.words(), f.described(), f.file, f.because(), earlier, end)}, nil
	}
	return []string{fmt.Sprintf("a %s is saved for %s (%s)%s%s. It is moved into the loop's controls before anything can start. %s", f.words(), f.described(), f.file, f.because(), earlier, end)}, nil
}

func localHoldEnds(path string) string {
	enroll, at := initCommandPrefix()+" local enroll", " -c "+commandQuote(path)
	return "This loop's controls are a local control record, which resume does not change. To end it for this loop alone: withdraw the claim with " + enroll + at + " --request --withdraw, " + enroll + at + " --show and " + enroll + at + " --approve DIGEST, then run " + initCommandPrefix() + " resume" + at + ", then enroll the loop again"
}

func savedHoldStatus(e env, path string, cfg *config.Config) bool {
	notes, err := savedHoldNotes(path, cfg)
	if err != nil {
		e.errf("status: %v.", err)
	}
	for _, note := range notes {
		e.errf("status: %s.", note)
	}
	return err == nil
}

func savedOutside(cmd, note string, lanes, dropQueued bool) savedHold {
	add := savedHold{Stop: cmd == "stop", Paused: cmd == "pause", Note: note}
	if lanes {
		at := time.Now().UTC()
		add.StopLanesAt, add.DropQueued = &at, dropQueued
	}
	return add
}

func holdOutsideControls(e env, path string, cfg *config.Config, cmd, note string, lanes, dropQueued bool) bool {
	add := savedOutside(cmd, note, lanes, dropQueued)
	add.heldLoop = heldLoopAt(path, cfg)
	_, file, err := saveHoldForLater(path, add)
	if err != nil {
		e.errf("the %s was not saved, neither in the loop's own controls nor outside them: %v. To end a running turn, stop it where it runs.", cmd, err)
		return false
	}
	e.errf("the %s could not be saved in the loop's own controls, so it is saved outside them, in %s. Every check reads it before it starts anything, and moves it into the loop's controls as soon as they can be written.", cmd, file)
	return true
}

func alsoHoldOutside(e env, cfg *config.Config, cmd, note string, lanes, dropQueued bool) bool {
	if !onlyRegistered(cfg) {
		return true
	}
	add := savedOutside(cmd, note, lanes, dropQueued)
	add.heldLoop = heldLoopAt(cfg.Path(), cfg)
	_, file, err := saveHoldForLater(cfg.Path(), add)
	if err != nil {
		e.errf(registeredOnlyLost, cmd, err)
		return false
	}
	e.errf(registeredOnlyText, cmd, file)
	return true
}

func holdUnreadableConfig(e env, path, cmd, note string, lanes, dropQueued, now bool) int {
	_, registered := registeredEntry(path)
	if _, err := os.Stat(path); err != nil && !registered && loadConfigRecord(path) == nil {
		return exitUsage
	}
	if !holdOutsideControls(e, path, nil, cmd, note, lanes, dropQueued) {
		return exitFailed
	}
	if now {
		e.errf("the running turn was not ended: stop it where it runs.")
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "%s saved; a turn that is running goes on\n", cmd)
	return exitOK
}

func holdWithoutFolder(e env, path, cmd, note, lost string, lanes, dropQueued, now bool) int {
	add := savedOutside(cmd, note, lanes, dropQueued)
	add.heldLoop = heldLoopAt(path, nil)
	h, file, err := saveHoldForLater(path, add)
	if err != nil {
		e.errf("the %s was not saved: %v. %s To end a running turn, stop it where it runs.", cmd, err, lost)
		return exitFailed
	}
	e.errf("the loop's own state folder is not known, so the %s is saved outside it, in %s. Nothing starts until the loop's folder is known; the %s then goes into its controls before anything can start.", cmd, file, h.words())
	e.errf("%s", lost)
	if now {
		e.errf("the running turn was not ended: stop it where it runs.")
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "%s saved; a turn that is running goes on\n", cmd)
	return exitOK
}

func clientHoldWithoutFolder(ctx context.Context, entry registry.Entry, r *clientHoldReport, opts holdOptions) bool {
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		cfg = nil
	}
	if lostStateFolder(entry.ConfigPath, cfg) == "" {
		return false
	}
	add := savedOutside(r.Operation, "", opts.Lanes, opts.DropQueued)
	add.heldLoop = heldLoopIn(entry.ConfigPath, entry.Loop, entry.StateDir)
	if _, _, err := saveHoldForLater(entry.ConfigPath, add); err != nil {
		r.notSaved = err
		return false
	}
	r.ControlSave, r.outside = "confirmed", outsideFolder
	if r.Operation == "stop" {
		r.CarriedOut, r.LeftBecause = "left_to_check", configChangedReason
		if opts.Now {
			r.Issues = append(r.Issues, "stop_now_failed")
		}
		if opts.Lanes {
			r.Lanes = &clientLanes{Requested: true}
		}
	}
	return true
}

const savedOutsideReason = "saved_outside_controls"

func clientHoldOutsideControls(ctx context.Context, entry registry.Entry, r *clientHoldReport, opts holdOptions, refused bool) bool {
	if entry.ID == "" || ctx.Err() != nil || r.ControlSave == "confirmed" || r.notSaved != nil {
		return false
	}
	if refused && !slices.Equal(r.Issues, []string{controlLockIssue}) {
		cannotBeSaved := []string{"binding_unavailable", "binding_changed", "control_unavailable"}
		if len(r.Issues) != 1 || !slices.Contains(cannotBeSaved, r.Issues[0]) {
			return false
		}
	}
	add := savedOutside(r.Operation, "", opts.Lanes, opts.DropQueued)
	add.heldLoop = heldLoopIn(entry.ConfigPath, entry.Loop, entry.StateDir)
	if _, _, err := saveHoldForLater(entry.ConfigPath, add); err != nil {
		r.notSaved = err
		return false
	}
	r.outside = outsideControls
	if slices.Contains(r.Issues, "binding_unavailable") || slices.Contains(r.Issues, "binding_changed") {
		r.outside = outsideConfig
	}
	r.ControlSave, r.Issues = "confirmed", []string{}
	if r.Operation == "stop" {
		r.LeftBecause = savedOutsideReason
	}
	return true
}

func reportLostStateFolder(ctx context.Context, cfg *config.Config) {
	c := cfg.Loop.Report
	if c == nil || !cfg.IsLoaded() || !c.ReportsEvent("await_user") || c.Format == "sessionpipe" || c.Format == "bb-push" {
		return
	}
	w, err := report.New(*c)
	if err != nil || w == nil {
		return
	}
	_ = w.Report(ctx, report.Event{Type: "await_user", Loop: cfg.Loop.Name, Text: stateFolderNote, At: time.Now().UTC(), Data: map[string]any{"hold": configChangedReason}})
}

const (
	outsideFolder   = "folder"
	outsideControls = "controls"
	outsideConfig   = "config"
	outsideTarget   = "target"
)

func stateFolderUnknown(entry registry.Entry) bool {
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		cfg = nil
	}
	return lostStateFolder(entry.ConfigPath, cfg) != ""
}

func outsideHolds(entry registry.Entry) (stop, paused bool, unread, why unreadHold) {
	cfg := entryHoldLoop(entry)
	found, err := holdsFor(entry.ConfigPath, cfg)
	if err != nil {
		text, short := savedHoldUnreadable(entry.ConfigPath, err), blockedHoldsShort
		var u unreadableHold
		if errors.As(err, &u) && savedHoldsBlocked() == "" {
			short = unreadHoldShort(u.file)
		}
		return false, false, unreadHold{text: strings.ToUpper(text[:1]) + text[1:] + ".", short: short}, unreadHold{}
	}
	for _, h := range found {
		if !h.settled {
			stop, paused = stop || h.Stop, paused || h.Paused
		}
	}
	return stop, paused, unread, whyHeld(entry, found)
}

func heldDetail(r clientStatusReport, commands bool) string {
	held := heldWords(r.stopOutside, r.pauseOutside)
	if held == "" {
		return ""
	}
	return " A " + held + " is saved outside its own controls, so nothing starts." + r.why.in(commands)
}

func heldWords(stop, paused bool) string {
	switch {
	case stop && paused:
		return "stop and a pause"
	case stop:
		return "stop"
	case paused:
		return "pause"
	}
	return ""
}

func heldOutside(entry registry.Entry, action string) bool {
	stop, paused, _, _ := outsideHolds(entry)
	return action == "stop" && stop || action == "pause" && paused
}

func outsideWhy(kind string) string {
	switch kind {
	case outsideFolder:
		return "looptender does not know which folder holds this loop's state"
	case outsideConfig:
		return "this loop's configuration cannot be used now"
	}
	return "this loop's own controls cannot be used now"
}

func outsideTurnGoesOn(kind string) bool {
	return kind == outsideFolder || kind == outsideConfig || kind == outsideTarget
}

func outsideReviewLines(action, kind string) []string {
	lines := []string{"The " + action + " is saved outside the loop's own controls, because " + outsideWhy(kind) + ". Nothing starts while it is saved there, and it goes into the loop's controls once they can be used."}
	if outsideTurnGoesOn(kind) {
		return append(lines, "A turn that is running goes on, and so do its lanes: stop them where they run, for example in BB.")
	}
	if action == "stop" {
		return append(lines, "A turn that is running is ended by the loop's next check where its agent allows that; its lanes keep running.")
	}
	return append(lines, "A running turn, a running check and its lanes keep going.")
}

func savedOutsideText(action, kind string) string {
	return map[string]string{"stop": "Stop", "pause": "Pause"}[action] + " saved outside the loop's own controls, because " + outsideWhy(kind) + ". Nothing starts while it is saved there."
}

func outsideOutcome(action, kind string) string {
	text := savedOutsideText(action, kind)
	switch {
	case kind == outsideTarget:
		text += " Its configuration names another conversation than the one the loop was moved to, so no check ends a running turn while it does. " + stopTargetEndIt
	case outsideTurnGoesOn(kind):
		text += " A turn that is running goes on, and so do its lanes: stop them where they run, for example in BB."
	case action == "stop":
		text += " The next check carries it out."
	}
	return text
}

func alsoOutside(r clientHoldReport) string {
	if r.outside == "" || r.ControlSave != "confirmed" {
		return ""
	}
	return " " + savedOutsideText(r.Operation, r.outside)
}
