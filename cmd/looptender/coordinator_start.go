package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
)

const (
	coordinatorStartHold       = "The coordinator launch from Studio did not confirm its start; check the session before resuming."
	terminalStartHold          = "The start of this loop from a terminal ended with an unknown outcome; it is never retried. Check the loop before resuming."
	coordinatorStartUnclear    = "Start unclear"
	coordinatorStarting        = "Starting"
	coordinatorLaunchLongest   = 5 * time.Minute
	coordinatorHoldLiftTimeout = 5 * time.Second
	coordinatorHoldLiftPoll    = 50 * time.Millisecond
)

type coordinatorStart struct {
	Running  bool       `json:"running,omitempty"`
	TurnedOn bool       `json:"turnedOn"`
	Since    *time.Time `json:"since,omitempty"`
	Text     string     `json:"text"`
}

func holdUnclearTerminalStart(slot *coordinatorLaunchSlot, stateDir string) error {
	_, err := control.Update(stateDir, func(f *control.File) { f.AwaitingUser, f.Note, f.AwaitingOrigin = true, terminalStartHold, nil })
	detail := terminalLaunchNotConfirmed
	if err != nil {
		detail = terminalLaunchNotHeld
	}
	_ = slot.end(coordinatorLaunchUncertain, detail)
	return err
}

func unclearTerminalStartText(name, cfgPath string, holdErr error) string {
	if holdErr != nil {
		return fmt.Sprintf("the start of loop %s ended without a clear result, and looptender could not hold the loop, so its agent may be running. The start is never retried. Look at it now with: looptender status -c %s  To stop it, run: looptender stop -c %s", name, shellQuote(cfgPath), shellQuote(cfgPath))
	}
	return fmt.Sprintf("the start of loop %s ended without a clear result. The loop is held for you and the start is never retried. To see its state, run: looptender status -c %s", name, shellQuote(cfgPath))
}

func holdCoordinatorStart(stateDir string) error {
	_, err := control.Update(stateDir, func(f *control.File) { f.AwaitingUser, f.Note = true, coordinatorStartHold })
	return err
}

func liftCoordinatorStartHold(stateDir string) error {
	deadline := time.Now().Add(coordinatorHoldLiftTimeout)
	for {
		_, err := control.Update(stateDir, func(f *control.File) {
			if f.AwaitingUser && f.Note == coordinatorStartHold {
				f.AwaitingUser, f.Note = false, ""
			}
		})
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(coordinatorHoldLiftPoll)
	}
}

func coordinatorTurnedOff(stateDir string) bool {
	j, _, err := incident.LoadWithPresence(stateDir)
	return err == nil && slices.ContainsFunc(j.Records, func(r incident.Record) bool {
		return r.ControlChange != nil && r.ControlChange.Operation == "disable"
	})
}

func latestCoordinatorLaunch(dir, loop, stateDir string) (entry *coordinatorLaunchEntry, newest bool) {
	clean, below := filepath.Clean(stateDir), string(filepath.Separator)+loop
	studio := strings.HasSuffix(clean, filepath.Join(below, "setup", "state"))
	terminal := !studio && strings.HasSuffix(clean, filepath.Join(below, "state"))
	if !studio && !terminal {
		return nil, false
	}
	rec, err := readCoordinatorLaunches(dir)
	if err != nil {
		return nil, false
	}
	for i := len(rec.Entries) - 1; i >= 0; i-- {
		if rec.Entries[i].Loop == loop && (rec.Entries[i].Via == coordinatorLaunchViaTerminal) == terminal {
			return &rec.Entries[i], i == len(rec.Entries)-1
		}
	}
	return nil, false
}

func coordinatorStartOf(loop, stateDir string, ctl control.File, now time.Time) *coordinatorStart {
	if ctl.SupersededBy != "" || ctl.Stop || ctl.Completed || (ctl.Enabled && !ctl.AwaitingUser) {
		return nil
	}
	held := ctl.AwaitingUser && (ctl.Note == coordinatorStartHold || ctl.Note == terminalStartHold)
	var entry *coordinatorLaunchEntry
	newest := false
	dir, err := coordinatorLaunchesDir()
	if err == nil {
		entry, newest = latestCoordinatorLaunch(dir, loop, stateDir)
	}
	unsettled := entry != nil && (entry.Outcome == coordinatorLaunchStarted || entry.Outcome == coordinatorLaunchUncertain)
	if !held && (ctl.Enabled || !unsettled) {
		return nil
	}
	if !ctl.Enabled && coordinatorTurnedOff(stateDir) {
		return nil
	}
	out := &coordinatorStart{TurnedOn: ctl.Enabled}
	from := "Studio"
	if (entry != nil && entry.Via == coordinatorLaunchViaTerminal) || (entry == nil && ctl.Note == terminalStartHold) {
		from = "a terminal"
	}
	if entry != nil {
		at := entry.At
		out.Since = &at
		if newest && entry.Outcome == coordinatorLaunchStarted && now.Sub(at) < coordinatorLaunchLongest && errors.Is(coordinatorLaunchProbe(dir), errCoordinatorLaunchBusy) {
			out.Running, out.Text = true, "Its launch from "+from+" is still running."
			return out
		}
	}
	out.Text = "Its start from " + from + " is unclear: Looptender could not confirm that its supervisor started, and nothing is retried. "
	if ctl.Enabled {
		out.Text += "It is held and sends nothing. Check the loop, then resume it to let the coordinator work, or stop it."
	} else {
		out.Text += "Supervision was never turned on. Run looptender start for it from an ordinary terminal, then resume it if it is held, or stop it."
	}
	return out
}

func (s *coordinatorStart) unclear() bool { return s != nil && !s.Running }

func (s *coordinatorStart) need(st *statusOut, identifiers bool) *dockNeed {
	n := dockHoldNeed(st, nil, identifiers)
	n.Waiting, n.By, n.Reason = "held", "unknown", s.Text
	n.Action = "Check the loop, then resume or stop it."
	if !s.TurnedOn {
		n.Action, n.Resume = "Start it from an ordinary terminal, or stop it.", ""
	}
	if s.Since != nil {
		n.Since, n.SinceEvidence = s.Since, "hold_recorded"
	}
	return n
}
