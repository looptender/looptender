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
	if _, err := snapshot.Lstat(file); errors.Is(err, os.ErrNotExist) {
		return nil, file, nil
	}
	raw, _, err := textfile.ReadRegularNoFollow(file, savedHoldLimit)
	if err != nil {
		return nil, file, err
	}
	var h savedHold
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&h) != nil || h.Version != 1 || !h.Stop && !h.Paused {
		return nil, file, errors.New("it does not hold a saved stop or pause")
	}
	return &h, file, nil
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
		return nil, file, err
	}
	defer l.Release()
	h, _, err := loadSavedHold(path)
	if err != nil {
		if err := moveUnreadableHold(file); err != nil {
			return nil, file, err
		}
		h = &savedHold{Stop: true}
	}
	if h == nil {
		h = &savedHold{}
	}
	h.Version, h.Config, h.At, h.Settled = 1, key, time.Now().UTC(), false
	h.Stop, h.Paused = h.Stop || add.Stop, h.Paused || add.Paused
	if add.StopLanesAt != nil {
		h.StopLanesAt, h.DropQueued = add.StopLanesAt, add.DropQueued
	}
	if add.Note != "" {
		h.Note = add.Note
	}
	return h, file, writeSavedHold(file, h)
}

func savedHoldUnreadable(path, file string, err error) string {
	return fmt.Sprintf("the stop or pause saved for this loop while its state folder was not known cannot be read: %s (%v). Nothing starts while the file is there. Run %s stop -c %s to save a stop again, or delete the file if this loop should run", file, err, initCommandPrefix(), commandQuote(path))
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
	h, file, err := loadSavedHold(path)
	if err != nil && file == "" {
		return nil
	}
	if err != nil {
		return errors.New(savedHoldUnreadable(path, file, err))
	}
	if h == nil || h.Settled {
		return nil
	}
	own := ownFolderNow(path, cfg)
	if own == "" {
		return nil
	}
	l, err := holdSavedHolds(ctx, file)
	if err != nil {
		return fmt.Errorf("the saved %s could not be moved into the loop's controls: %w", h.words(), err)
	}
	defer l.Release()
	if h, _, err = loadSavedHold(path); err != nil {
		return errors.New(savedHoldUnreadable(path, file, err))
	}
	if h == nil || h.Settled {
		return nil
	}
	if err := moveHoldIntoControls(ctx, path, own, cfg, h); err != nil {
		return fmt.Errorf("the saved %s could not be moved into the loop's controls, so nothing starts: %w", h.words(), err)
	}
	h.Settled = true
	return writeSavedHold(file, h)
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

func keptBySavedHold(path string) *savedHold {
	if h, _, err := loadSavedHold(path); err == nil && h != nil {
		return h
	}
	return nil
}

func forgetSavedHold(ctx context.Context, path string) error {
	file, err := savedHoldFile(path)
	if err != nil {
		return nil
	}
	if _, err := snapshot.Lstat(file); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	l, err := holdSavedHolds(ctx, file)
	if err != nil {
		return err
	}
	defer l.Release()
	return os.Remove(file)
}

func forgetSettledHold(ctx context.Context, path string) {
	if h := keptBySavedHold(path); h != nil && h.Settled {
		_ = forgetSavedHold(ctx, path)
	}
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
	moved.Config = key
	return writeSavedHold(next, &moved)
}

func savedHoldStatus(e env, path string) bool {
	h, file, err := loadSavedHold(path)
	switch {
	case err != nil && file != "":
		e.errf("status: %s.", savedHoldUnreadable(path, file, err))
		return false
	case h == nil || h.Settled:
		return true
	}
	e.errf("status: a %s is saved for this loop (%s). It is moved into the loop's controls before anything can start.", h.words(), file)
	return true
}

func holdWithoutFolder(e env, path, cmd, note, lost string, lanes, dropQueued, now bool) int {
	add := savedHold{Stop: cmd == "stop", Paused: cmd == "pause", Note: note}
	if lanes {
		at := time.Now().UTC()
		add.StopLanesAt, add.DropQueued = &at, dropQueued
	}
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

func clientHoldWithoutFolder(ctx context.Context, entry registry.Entry, r *clientHoldReport, opts holdOptions) bool {
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		cfg = nil
	}
	if lostStateFolder(entry.ConfigPath, cfg) == "" {
		return false
	}
	add := savedHold{Stop: r.Operation == "stop", Paused: r.Operation == "pause"}
	if opts.Lanes {
		at := time.Now().UTC()
		add.StopLanesAt, add.DropQueued = &at, opts.DropQueued
	}
	r.ControlSave = "unconfirmed"
	if _, _, err := saveHoldForLater(ctx, entry.ConfigPath, add); err != nil {
		return false
	}
	r.ControlSave = "confirmed"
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

func holdCommandWithoutFolder(entry registry.Entry, action string) string {
	if action != "stop" && action != "pause" {
		return ""
	}
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		cfg = nil
	}
	if lostStateFolder(entry.ConfigPath, cfg) == "" {
		return ""
	}
	return initCommandPrefix() + " " + action + " -c " + commandQuote(entry.ConfigPath)
}

func holdWithoutFolderText(command string) string {
	return "looptender does not know which folder holds this loop's state. To save it from a terminal, run: " + command
}
