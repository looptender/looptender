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

// A panel that changes loops opens only for the caller that started it. A
// panel an agent started would then keep a person's own panel (the menu
// app, or looptender panel from a terminal) out until it idled away. A
// takeover lets the person in: a person's opener asks the running panel to
// yield, and the panel stops cleanly when all of these hold, decided by the
// server itself:
//
//   - it can change loops and an agent started it (a person's panel is never
//     taken over, by anyone);
//   - the system shows the process that asked carries no agent identity, as
//     for a person's window (panel_peer.go); the caller a client declares is
//     not trusted;
//   - nothing is in flight: no change request is being answered and no
//     provider sign-in is running. New change requests are refused from the
//     moment the takeover is accepted.
//
// Before stopping it records what happened in takeover.json in its private
// directory; the opener then starts the person's panel and reports it. A
// takeover that cannot be recorded does not happen.

const panelTakeoverName = "takeover.json"

// panelTakeoverRecord is the last takeover in a panel directory.
type panelTakeoverRecord struct {
	SchemaVersion int       `json:"schemaVersion"`
	At            time.Time `json:"at"`
	// By is who took over; only "person" is ever written.
	By string `json:"by"`
	// Replaced is the panel that stopped: an agent's.
	Replaced panelTakeoverReplaced `json:"replaced"`
}

type panelTakeoverReplaced struct {
	Instance       string    `json:"instance"`
	StartedAt      time.Time `json:"startedAt"`
	Mode           string    `json:"mode"` // controls or all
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

// panelBeginGap, when set by a test, runs between counting a change
// request and reading closing: the window where a takeover may arrive.
var panelBeginGap func()

// beginChange counts a change request in flight unless a takeover was
// accepted; the caller ends it with inFlight.Add(-1). The request is counted
// before closing is read, and panelYield sets closing before it reads the
// count, so whichever comes second sees the other.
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

// panelMayTakeOver says whether this caller may ask the running panel to
// yield. The server decides again from what the system shows.
func panelMayTakeOver(rec panelRecord, callerKind string) bool {
	return rec.mode() > panelReadOnly && rec.BuildAuthority == "agent" && callerKind == "person"
}

// panelYield is the server's answer to a takeover request. On true the
// panel has recorded the takeover, refuses new changes and must stop.
func panelYield(state *panelState, rec panelRecord, peerAgent bool, busy func() bool, dir string) (bool, string) {
	switch {
	case rec.mode() == panelReadOnly:
		return false, panelTakeoverReadOnly
	case rec.BuildAuthority != "agent":
		return false, panelTakeoverPersonPanel
	case peerAgent:
		return false, panelTakeoverAgentPeer
	}
	// closing is set before in-flight work is counted; a change request
	// counts itself before it reads closing (panelHandler.ServeHTTP).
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

// readPanelTakeover reads the last takeover recorded in dir.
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

// connecting says whether a provider sign-in this panel started is still
// running.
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

// panelTakeOverAt asks the agent-started panel in dir to yield to this
// person's opener and waits until it has finished. It returns the recorded
// takeover. Under the panel-open lock, like a stop.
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
