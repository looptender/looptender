package main

import (
	"bytes"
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
	savedHoldsLock     = "saved-holds"
	savedHoldLimit     = 64 << 10
	savedHoldLockWait  = 3 * time.Second
	savedHoldKeepsText = "The first resume ends the hold and keeps the %s; a second resume lifts it."
)

type savedHold struct {
	Version     int        `json:"version"`
	Config      string     `json:"config"`
	Stop        bool       `json:"stop,omitempty"`
	Paused      bool       `json:"paused,omitempty"`
	StopLanesAt *time.Time `json:"stopLanesAt,omitempty"`
	DropQueued  bool       `json:"dropQueued,omitempty"`
	Note        string     `json:"note,omitempty"`
	At          time.Time  `json:"at"`
	Settled     bool       `json:"settled,omitempty"`
	In          string     `json:"in,omitempty"`
	Loop        string     `json:"loop,omitempty"`
	Names       []string   `json:"names,omitempty"`
	Places      []string   `json:"places,omitempty"`
	KeepOnce    bool       `json:"keepOnce,omitempty"`
	Lifted      bool       `json:"lifted,omitempty"`
	Elsewhere   []heldPath `json:"elsewhere,omitempty"`
}

type heldPath struct {
	Config string `json:"config"`
	In     string `json:"in,omitempty"`
	Lifted bool   `json:"lifted,omitempty"`
}

type foundHold struct {
	*savedHold
	file, key, in string
}

func (f foundHold) own() bool { return f.Config == f.key }

func (f foundHold) place() int {
	return slices.IndexFunc(f.Elsewhere, func(p heldPath) bool { return p.Config == f.key })
}

func (f foundHold) settled() bool {
	if f.own() {
		return f.Settled && f.here(f.In)
	}
	i := f.place()
	return i >= 0 && f.here(f.Elsewhere[i].In)
}

func (f foundHold) here(in string) bool { return in == "" || f.in == "" || in == f.in }

func (f foundHold) lifted() bool {
	if f.own() {
		return f.Lifted
	}
	i := f.place()
	return i >= 0 && f.Elsewhere[i].Lifted
}

func (h *savedHold) named(loop string) bool {
	return loop != "" && (h.Loop == loop || slices.Contains(h.Names, loop))
}

func (h *savedHold) shares(places []string) bool {
	return slices.ContainsFunc(h.Places, func(at string) bool { return slices.Contains(places, at) })
}

func heldIn(path string, cfg *config.Config) string {
	own := ownFolderNow(path, cfg)
	if own == "" {
		return ""
	}
	if info, err := os.Stat(own); err == nil {
		if id := freezeNativeID(info); id != "" {
			return id
		}
	}
	return own
}

func heldPlaces(path string, cfg *config.Config) []string {
	var places []string
	for _, at := range []string{path, ownFolderNow(path, cfg)} {
		if at == "" {
			continue
		}
		if info, err := os.Stat(at); err == nil {
			if id := freezeNativeID(info); id != "" {
				places = append(places, id)
			}
		}
	}
	return places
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
	if h.StopLanesAt != nil {
		f.StopLanesAt, f.StopLanesDropQueued = h.StopLanesAt, h.DropQueued
	}
	if h.Note != "" {
		f.Note = h.Note
	}
}

func savedHoldKey(path string) (string, error) {
	real, err := canonicalFuturePath(path)
	if err != nil {
		return "", err
	}
	return spelledOnDisk(real), nil
}

func savedHoldFile(path string) (string, error) {
	key, err := savedHoldKey(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(key))
	return userdir.State("saved-holds", hex.EncodeToString(sum[:])+".json")
}

func loadSavedHold(path string) (*savedHold, string, error) {
	file, err := savedHoldFile(path)
	if err != nil {
		return nil, "", err
	}
	h, err := readSavedHold(file)
	return h, file, err
}

func readSavedHold(file string) (*savedHold, error) {
	if _, err := snapshot.Lstat(file); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	raw, _, err := textfile.ReadRegularNoFollow(file, savedHoldLimit)
	if err != nil {
		return nil, err
	}
	var h savedHold
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&h) != nil || h.Version != 1 || !h.Stop && !h.Paused {
		return nil, errors.New("it does not hold a saved stop or pause")
	}
	return &h, nil
}

type unreadableHold struct {
	file string
	err  error
}

func (u unreadableHold) Error() string { return u.err.Error() }

func (u unreadableHold) Unwrap() error { return u.err }

func holdOfAnotherLoop(file, loop string) bool {
	reg, err := registryDirectory("")
	if err != nil {
		return false
	}
	entries, err := registry.Load(reg)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries.Entries, func(entry registry.Entry) bool {
		if entry.Loop == loop {
			return false
		}
		if _, err := os.Stat(entry.ConfigPath); err != nil {
			return false
		}
		at, err := savedHoldFile(entry.ConfigPath)
		return err == nil && at == file
	})
}

func holdsFor(path string, cfg *config.Config) ([]foundHold, string, error) {
	h, file, err := loadSavedHold(path)
	if err != nil || file == "" {
		return nil, file, err
	}
	key, err := savedHoldKey(path)
	if err != nil {
		return nil, "", err
	}
	var found []foundHold
	in := heldIn(path, cfg)
	if h != nil {
		h.Config = key
		if f := (foundHold{h, file, key, in}); !f.lifted() {
			found = append(found, f)
		}
	}
	loop, places := heldLoopName(path, cfg), heldPlaces(path, cfg)
	if loop == "" {
		return found, file, nil
	}
	dir := filepath.Dir(file)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, file, err
	}
	for _, entry := range entries {
		at := filepath.Join(dir, entry.Name())
		if at == file || filepath.Ext(at) != ".json" {
			continue
		}
		h, err := readSavedHold(at)
		if err != nil {
			if holdOfAnotherLoop(at, loop) {
				continue
			}
			return nil, file, unreadableHold{at, err}
		}
		if h == nil || h.Config == key || !h.named(loop) && !h.shares(places) || h.Lifted && h.shares(places) {
			continue
		}
		if f := (foundHold{h, at, key, in}); !f.lifted() {
			found = append(found, f)
		}
	}
	return found, file, nil
}

func heldLoopName(path string, cfg *config.Config) string {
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
		return fmt.Sprintf("%s is %s, not %s. Look at it, then move it away: %s", path, kindOfPlace(info), want, aside)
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

func savedHoldsBlocked(file string) string {
	dir := filepath.Dir(file)
	if at := blockedPlace(dir, true); at != "" {
		return at
	}
	return blockedPlace(filepath.Join(dir, savedHoldsLock+".lock"), false)
}

func savedHoldsError(file string, err error) error {
	if at := savedHoldsBlocked(file); err != nil && at != "" {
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

func writeSavedHold(file string, h *savedHold) error {
	raw, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(file, append(raw, '\n'), 0o600, true)
}

func holdSavedHolds(ctx context.Context, file string) (*lock.Lock, error) {
	dir := filepath.Dir(file)
	for until := time.Now().Add(savedHoldLockWait); ; {
		l, err := lock.AcquireNamed(dir, savedHoldsLock)
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(until) || ctx.Err() != nil {
			return l, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func saveHoldForLater(ctx context.Context, path string, add savedHold) (*savedHold, string, error) {
	key, err := savedHoldKey(path)
	if err != nil {
		return nil, "", err
	}
	file, err := savedHoldFile(path)
	if err != nil {
		return nil, "", err
	}
	l, err := holdSavedHolds(ctx, file)
	if err != nil {
		return nil, file, savedHoldsError(file, err)
	}
	defer l.Release()
	h, _, err := loadSavedHold(path)
	if err != nil {
		if err := moveUnreadableHold(file); err != nil {
			return nil, file, err
		}
		h = &savedHold{Stop: true}
	}
	if h == nil || h.Lifted {
		h = &savedHold{}
	}
	h.Version, h.Config, h.At, h.Settled, h.In = 1, key, time.Now().UTC(), false, ""
	h.Stop, h.Paused = h.Stop || add.Stop, h.Paused || add.Paused
	h.KeepOnce, h.Elsewhere = h.KeepOnce || add.KeepOnce, nil
	if add.Loop != "" {
		h.Loop = add.Loop
	}
	if len(add.Names) > 0 {
		h.Names = add.Names
	}
	if len(add.Places) > 0 {
		h.Places = add.Places
	}
	if add.StopLanesAt != nil {
		h.StopLanesAt, h.DropQueued = add.StopLanesAt, add.DropQueued
	}
	if add.Note != "" {
		h.Note = add.Note
	}
	return h, file, writeSavedHold(file, h)
}

func savedHoldUnreadable(path, file string, err error) string {
	if at := savedHoldsBlocked(file); at != "" {
		return "the stops and pauses saved outside the loops' own state folders cannot be read, and nothing starts until they can: " + at
	}
	var other unreadableHold
	if errors.As(err, &other) {
		aside := map[bool]string{true: "move ", false: "mv "}[runtime.GOOS == "windows"]
		return fmt.Sprintf("a stop or pause saved outside a loop's state folder cannot be read, and it may be for this loop: %s (%v). Nothing starts while the file is there. Look at it, then move it away: %s%s %s", other.file, other.err, aside, commandQuote(other.file), commandQuote(other.file+".aside"))
	}
	return fmt.Sprintf("the stop or pause saved for this loop outside its state folder cannot be read: %s (%v). Nothing starts while the file is there. Run %s stop -c %s to save a stop again, or delete the file if this loop should run", file, err, initCommandPrefix(), commandQuote(path))
}

func ownFolderNow(path string, cfg *config.Config) string {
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
	found, file, err := holdsFor(path, cfg)
	if err != nil && file == "" {
		return nil
	}
	if err != nil {
		return errors.New(savedHoldUnreadable(path, file, err))
	}
	if !slices.ContainsFunc(found, func(f foundHold) bool { return !f.settled() }) {
		return nil
	}
	own := ownFolderNow(path, cfg)
	if own == "" {
		return nil
	}
	l, err := holdSavedHolds(ctx, file)
	if err != nil {
		return fmt.Errorf("a stop or pause saved outside the loop's state folder could not be moved into its controls: %w", savedHoldsError(file, err))
	}
	defer l.Release()
	if found, _, err = holdsFor(path, cfg); err != nil {
		return errors.New(savedHoldUnreadable(path, file, err))
	}
	for _, f := range found {
		if f.settled() {
			continue
		}
		if err := moveHoldIntoControls(ctx, path, own, cfg, f.savedHold); err != nil {
			return fmt.Errorf("the saved %s could not be moved into the loop's controls, so nothing starts: %w", f.words(), controlsError(own, err))
		}
		if f.own() {
			f.Settled, f.In = true, f.in
		} else {
			f.Elsewhere = append(slices.DeleteFunc(f.Elsewhere, func(p heldPath) bool { return p.Config == f.key }), heldPath{Config: f.key, In: f.in})
		}
		if err := writeSavedHold(f.file, f.savedHold); err != nil {
			return err
		}
	}
	return nil
}

func overlaySavedHold(cfg *config.Config) func(*control.File) error {
	path := cfg.Path()
	return func(f *control.File) error {
		found, file, err := holdsFor(path, cfg)
		if err != nil && file == "" {
			return nil
		}
		if err != nil {
			return errors.New(savedHoldUnreadable(path, file, err))
		}
		for _, h := range found {
			if !h.settled() {
				h.apply(f)
			}
		}
		return nil
	}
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

func moveHoldIntoControls(ctx context.Context, path, own string, cfg *config.Config, h *savedHold) error {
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
		if err := saveLocalHold(ctx, req, nil); err != nil {
			return err
		}
	}
	if local {
		return nil
	}
	f, err := updateHoldFromAnnotated(own, map[bool]string{true: "stop", false: "pause"}[h.Stop], "", func(f *control.File) error {
		h.apply(f)
		return nil
	}, nil)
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
	if err != nil {
		e.errf("%s refused: %v", command, err)
	}
	return err != nil
}

func keptBySavedHold(path string, cfg *config.Config) *savedHold {
	found, _, err := holdsFor(path, cfg)
	if err != nil {
		return nil
	}
	var kept *savedHold
	for _, f := range found {
		if !f.settled() {
			continue
		}
		if kept == nil {
			kept = &savedHold{}
		}
		if f.KeepOnce {
			kept.Stop, kept.Paused = kept.Stop || f.Stop, kept.Paused || f.Paused
		}
	}
	return kept
}

func liftSavedHolds(ctx context.Context, path string, cfg *config.Config) error {
	found, file, err := holdsFor(path, cfg)
	if err != nil || len(found) == 0 {
		return nil
	}
	l, err := holdSavedHolds(ctx, file)
	if err != nil {
		return savedHoldsError(file, err)
	}
	defer l.Release()
	if found, _, err = holdsFor(path, cfg); err != nil {
		return err
	}
	for _, f := range found {
		switch {
		case !f.settled():
			continue
		case f.own():
			f.Lifted = true
			err = errors.Join(err, writeSavedHold(f.file, f.savedHold))
		default:
			f.Elsewhere[f.place()].Lifted = true
			err = errors.Join(err, writeSavedHold(f.file, f.savedHold))
		}
	}
	return err
}

func setUnreadableHoldAside(ctx context.Context, path string) error {
	_, file, err := loadSavedHold(path)
	if err == nil || file == "" {
		return nil
	}
	l, err := holdSavedHolds(ctx, file)
	if err != nil {
		return err
	}
	defer l.Release()
	if _, _, err := loadSavedHold(path); err == nil {
		return nil
	}
	return moveUnreadableHold(file)
}

func moveUnreadableHold(file string) error {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	return os.Rename(file, file+".unreadable-"+hex.EncodeToString(suffix[:]))
}

func carrySavedHold(ctx context.Context, from, to string) error {
	h, file, err := loadSavedHold(from)
	if err != nil && file != "" {
		return errors.New(savedHoldUnreadable(from, file, err))
	}
	if h == nil {
		return nil
	}
	next, err := savedHoldFile(to)
	if err != nil {
		return err
	}
	key, err := savedHoldKey(to)
	if err != nil {
		return err
	}
	l, err := holdSavedHolds(ctx, next)
	if err != nil {
		return err
	}
	defer l.Release()
	moved := *h
	moved.Config, moved.Elsewhere = key, nil
	if err := writeSavedHold(next, &moved); err != nil || !h.Settled || next == file {
		return err
	}
	h.Elsewhere = append(slices.DeleteFunc(h.Elsewhere, func(p heldPath) bool { return p.Config == key }), heldPath{Config: key, In: h.In, Lifted: h.Lifted})
	return writeSavedHold(file, h)
}

func savedHoldNotes(path string, cfg *config.Config) ([]string, error) {
	loop := heldLoopName(path, cfg)
	found, file, err := holdsFor(path, cfg)
	if err != nil && file != "" {
		return nil, errors.New(savedHoldUnreadable(path, file, err))
	}
	resume := initCommandPrefix() + " resume -c " + commandQuote(path)
	var notes []string
	for _, f := range found {
		from := "saved for this loop"
		if !f.own() {
			from = fmt.Sprintf("saved for %s, a configuration whose loop has the same name, %s, so it holds this loop too", f.Config, loop)
			if !f.named(loop) {
				from = fmt.Sprintf("saved for %s, whose loop was named %s and had the same state folder or configuration file, so it holds this loop too", f.Config, f.Loop)
			}
		}
		lift := "To lift it: " + resume
		if f.KeepOnce {
			lift += " (run it twice: the first one ends other holds and keeps this one)"
		}
		at := f.At.UTC().Format(time.RFC3339)
		if f.settled() {
			notes = append(notes, fmt.Sprintf("the %s in this loop's controls was %s on %s (%s). %s", f.words(), from, at, f.file, lift))
			continue
		}
		notes = append(notes, fmt.Sprintf("a %s is %s, on %s (%s). It is moved into the loop's controls before anything can start. %s", f.words(), from, at, f.file, lift))
	}
	return notes, nil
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
	add.Loop, add.Places = heldLoopName(path, cfg), heldPlaces(path, cfg)
	_, file, err := saveHoldForLater(e.ctx, path, add)
	if err != nil {
		e.errf("the %s was not saved, neither in the loop's own controls nor outside them: %v. To end a running turn, stop it where it runs.", cmd, err)
		return false
	}
	e.errf("the %s could not be saved in the loop's own controls, so it is saved outside them, in %s. Every check reads it before it starts anything, and moves it into the loop's controls as soon as they can be written.", cmd, file)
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
	add.Loop, add.Places, add.KeepOnce = heldLoopName(path, nil), heldPlaces(path, nil), true
	h, file, err := saveHoldForLater(e.ctx, path, add)
	if err != nil {
		e.errf("the %s was not saved: %v. %s To end a running turn, stop it where it runs.", cmd, err, lost)
		return exitFailed
	}
	e.errf("the loop's own state folder is not known, so the %s is saved outside it, in %s. Nothing starts until the loop's folder is known; the %s then goes into its controls before anything can start.", cmd, file, h.words())
	e.errf("%s", lost)
	e.errf(savedHoldKeepsText, h.words())
	if now {
		e.errf("the running turn was not ended: stop it where it runs.")
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "%s saved; a turn that is running goes on\n", cmd)
	return exitOK
}

func (h *savedHold) nameEntry(entry registry.Entry, cfg *config.Config) {
	h.Loop, h.Places = heldLoopName(entry.ConfigPath, cfg), heldPlaces(entry.ConfigPath, cfg)
	if h.Loop != entry.Loop {
		h.Names = []string{entry.Loop}
	}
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
	add.nameEntry(entry, cfg)
	add.KeepOnce = true
	if _, _, err := saveHoldForLater(ctx, entry.ConfigPath, add); err != nil {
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
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		cfg = nil
	}
	add.nameEntry(entry, cfg)
	if _, _, err := saveHoldForLater(ctx, entry.ConfigPath, add); err != nil {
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
)

func stateFolderUnknown(entry registry.Entry) bool {
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		cfg = nil
	}
	return lostStateFolder(entry.ConfigPath, cfg) != ""
}

func outsideHolds(entry registry.Entry) (stop, paused bool) {
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		cfg = nil
	}
	found, _, err := holdsFor(entry.ConfigPath, cfg)
	if err != nil {
		return false, false
	}
	for _, h := range found {
		if !h.settled() {
			stop, paused = stop || h.Stop, paused || h.Paused
		}
	}
	return stop, paused
}

func heldDetail(r clientStatusReport) string {
	held := heldWords(r.stopOutside, r.pauseOutside)
	if held == "" {
		return ""
	}
	return " A " + held + " is saved outside its own controls, so nothing starts."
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
	stop, paused := outsideHolds(entry)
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

func outsideReviewLines(action, kind string) []string {
	lines := []string{"The " + action + " is saved outside the loop's own controls, because " + outsideWhy(kind) + ". Nothing starts while it is saved there, and it goes into the loop's controls once they can be used."}
	if kind == outsideFolder {
		return append(lines, "A turn that is running goes on, and so do its lanes: stop them where they run.")
	}
	if action == "stop" {
		return append(lines, "A turn that is running is ended by the loop's next check where its agent allows that; its lanes keep running.")
	}
	return append(lines, "A running turn, a running check and its lanes keep going.")
}

func outsideOutcome(action, kind string) string {
	text := map[string]string{"stop": "Stop", "pause": "Pause"}[action] + " saved outside the loop's own controls, because " + outsideWhy(kind) + ". Nothing starts while it is saved there."
	switch {
	case kind == outsideFolder:
		text += " A turn that is running goes on: stop it where it runs."
	case action == "stop":
		text += " The next check carries it out."
	}
	return text
}
