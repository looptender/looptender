package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

type laneUseStatus struct {
	Working    *int       `json:"working,omitempty"`
	Slots      int        `json:"slots"`
	Verified   bool       `json:"verified"`
	NoneSince  *time.Time `json:"noneSince,omitempty"`
	LineSentAt *time.Time `json:"lineSentAt,omitempty"`

	noneFor      time.Duration
	withLastWake bool
}

type laneEvents struct {
	last       *state.Event
	lines      map[time.Time]bool
	lineSentAt time.Time
	lastWakeAt time.Time
}

func readLaneEvents(stateDir string) laneEvents {
	out := laneEvents{lines: map[time.Time]bool{}}
	data, err := awayTail(filepath.Join(stateDir, state.LogName))
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), awayTailBytes)
	for sc.Scan() {
		var ev state.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Event != "tick" {
			continue
		}
		if dry, _ := ev.Extra["dryRun"].(bool); dry {
			continue
		}
		at := ev.At.UTC()
		out.last = &ev
		if ev.Action == "wake" {
			out.lastWakeAt = at
		}
		if ev.LanesLine {
			out.lines[at], out.lineSentAt = true, at
		}
	}
	return out
}

func laneUseOf(l config.Loop) *laneUseStatus {
	if l.Progress.LaneSlots <= 0 {
		return nil
	}
	s := &laneUseStatus{Slots: l.Progress.LaneSlots}
	events := readLaneEvents(l.StateDir)
	if !events.lineSentAt.IsZero() {
		s.LineSentAt = &events.lineSentAt
		s.withLastWake = events.lineSentAt.Equal(events.lastWakeAt)
	}
	last := events.last
	if last == nil || last.LanesWorking == nil {
		return s
	}
	s.Working = last.LanesWorking
	s.Verified = last.LanesVerified != nil && *last.LanesVerified
	if !s.Verified || *s.Working > 0 {
		return s
	}
	if r, err := state.LoadLaneIdle(l.StateDir); err == nil && r != nil && r.CheckedAt.Equal(last.At) {
		s.NoneSince, s.noneFor = &r.Since, r.NoneFor()
	}
	return s
}

func (s *laneUseStatus) line() string {
	if !s.Verified || s.Working == nil {
		return "lanes: not verified at the last check"
	}
	text := fmt.Sprintf("lanes: %d of %d working", *s.Working, s.Slots)
	if s.NoneSince == nil {
		return text
	}
	if s.noneFor >= time.Minute {
		text += ", none for " + strings.TrimSuffix(s.noneFor.Truncate(time.Minute).String(), "0s")
	}
	if s.withLastWake {
		text += "; told with the last wake"
	}
	return text
}
