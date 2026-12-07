package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const panelTakeoverName = "takeover.json"

type panelTakeoverRecord struct {
	SchemaVersion int                   `json:"schemaVersion"`
	At            time.Time             `json:"at"`
	By            string                `json:"by"`
	Replaced      panelTakeoverReplaced `json:"replaced"`
}

type panelTakeoverReplaced struct {
	Instance       string    `json:"instance"`
	StartedAt      time.Time `json:"startedAt"`
	Mode           string    `json:"mode"`
	BuildAuthority string    `json:"buildAuthority"`
	Version        string    `json:"version,omitempty"`
}

const (
	panelTakeoverPersonPanel = "refused: this panel was started by a person, and a person's panel is never taken over"
	panelTakeoverReadOnly    = "refused: this panel cannot change loops, so any caller can open it as it is"
	panelTakeoverAgentPeer   = "refused: the process asking, or one of its parents, carries a BB thread or supervisor marker, or could not be read; only a person's opener takes over an agent's panel"
	panelTakeoverBusy        = "refused: an action is in flight on this panel; try again when it has finished, or run looptender panel stop"
	panelTakeoverUnrecorded  = "refused: the takeover could not be recorded, so the panel keeps running"
)

var panelBeginGap func()

func (s *panelState) beginChange() bool {
	s.inFlight.Add(1)
	if panelBeginGap != nil {
		panelBeginGap()
	}
	if s.closing.Load() {
		s.inFlight.Add(-1)
		return false
	}
	return true
}

func panelMayTakeOver(rec panelRecord, callerKind string) bool {
	return rec.mode() > panelReadOnly && rec.BuildAuthority == "agent" && callerKind == "person"
}

func panelYield(state *panelState, rec panelRecord, peerAgent bool, busy func() bool, dir string) (bool, string) {
	switch {
	case rec.mode() == panelReadOnly:
		return false, panelTakeoverReadOnly
	case rec.BuildAuthority != "agent":
		return false, panelTakeoverPersonPanel
	case peerAgent:
		return false, panelTakeoverAgentPeer
	}
	if state.closing.Swap(true) {
		return false, panelTakeoverBusy
	}
	if state.inFlight.Load() > 0 || (busy != nil && busy()) {
		state.closing.Store(false)
		return false, panelTakeoverBusy
	}
	mode := "controls"
	if rec.mode() == panelFullMode {
		mode = "all"
	}
	t := panelTakeoverRecord{SchemaVersion: 1, At: state.now().UTC().Truncate(time.Second), By: "person",
		Replaced: panelTakeoverReplaced{Instance: rec.Instance, StartedAt: rec.StartedAt, Mode: mode, BuildAuthority: rec.BuildAuthority, Version: rec.Version}}
	if dir == "" || writePanelTakeover(dir, t) != nil {
		state.closing.Store(false)
		return false, panelTakeoverUnrecorded
	}
	return true, ""
}

func writePanelTakeover(dir string, t panelTakeoverRecord) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".takeover-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(f.Name(), filepath.Join(dir, panelTakeoverName))
}

func readPanelTakeover(dir string) (panelTakeoverRecord, bool) {
	var t panelTakeoverRecord
	path := filepath.Join(dir, panelTakeoverName)
	info, err := snapshot.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return t, false
	}
	f, err := snapshot.Open(path)
	if err != nil {
		return t, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &t) != nil || t.SchemaVersion != 1 || t.By != "person" || t.At.IsZero() {
		return panelTakeoverRecord{}, false
	}
	return t, true
}

func (c *panelChanges) connecting() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.connectAttempts {
		select {
		case <-a.done:
		default:
			return true
		}
	}
	return false
}

func panelTakeOverAt(e env, dir string) (panelTakeoverRecord, error) {
	lk, err := acquirePanelOpenLock(e.ctx, dir)
	if err != nil {
		return panelTakeoverRecord{}, err
	}
	defer lk.Release()
	presence, rec := panelFind(e.ctx, dir)
	if presence == panelAbsent {
		return panelTakeoverRecord{}, errors.New("the panel stopped before it could be taken over; run looptender panel again")
	}
	if presence != panelRunning || !panelMayTakeOver(rec, panelCallerKind()) {
		return panelTakeoverRecord{}, errors.New("the running panel cannot be taken over from here")
	}
	if _, err := panelControl(e.ctx, dir, panelRequest{Op: "takeover", CallerKind: panelCallerKind(), Caller: panelCallerHash()}); err != nil {
		return panelTakeoverRecord{}, err
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !panelServerHeld(dir) {
			t, ok := readPanelTakeover(dir)
			if !ok || t.Replaced.Instance != rec.Instance {
				return panelTakeoverRecord{}, errors.New("the panel stopped but its takeover record is missing")
			}
			return t, nil
		}
	}
	return panelTakeoverRecord{}, errors.New("the panel agreed to the takeover and has not finished stopping")
}
