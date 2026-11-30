package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

// idleSpacingStatus shows loop.progress.idle_spacing as the last check left
// it. It is historical: the next check compares the facts again, and any
// change wakes the session at once.
type idleSpacingStatus struct {
	Enabled bool   `json:"enabled"`
	First   string `json:"first,omitempty"`
	Max     string `json:"max,omitempty"`
	// HoldAfter is idle_spacing.hold_after: the loop is held for a person
	// in place of the idle wake that would follow that many unchanged
	// ones. Absent when off.
	HoldAfter int `json:"holdAfter,omitempty"`
	// Unchanged counts consecutive idle wakes after which no watched fact
	// changed, up to the last one.
	Unchanged  int        `json:"unchanged,omitempty"`
	LastWakeAt *time.Time `json:"lastIdleWakeAt,omitempty"`
	// NextIdleWakeAt and Wait are set when the last check spaced the next
	// idle wake: when it is due, and the fixed reason code.
	NextIdleWakeAt *time.Time `json:"nextIdleWakeAt,omitempty"`
	Wait           string     `json:"wait,omitempty"`
	// SpacedTotal counts the idle wakes the rule spaced over the days kept
	// in Days. It is history, never a decision input.
	SpacedTotal int                   `json:"spacedTotal"`
	Days        []state.IdleSpacedDay `json:"days,omitempty"`
	// WhileOff is what was counted while the rule was off, from
	// idle-repeat.json. Absent while the rule is on, and when it is off with
	// nothing counted. It is history and an estimate, never a decision input.
	WhileOff *idleRepeatStatus `json:"whileOff,omitempty"`
}

// idleRepeatStatus is what was counted for a loop with idle spacing off.
// Availability is recorded, or unavailable with Reason record_unreadable
// when idle-repeat.json cannot be read, is malformed or has a version this
// build does not know: the counts are then absent and nothing is counted
// until the file is removed.
//
// The counts cover only the checks of a build that keeps the record, made
// while the rule was off and the record readable: Wakes are ordinary idle
// wakes the adapter accepted then; Unchanged those sent with no watched fact
// changed since the idle wake before; WouldWait those of Unchanged the rule
// would have made wait at ReplayFirst and ReplayMax, its defaults. Since is
// the first UTC day with a count. WouldWait is an estimate: it takes a wake
// that changed nothing to be one that would have changed nothing whenever it
// was sent. No wake was withheld.
type idleRepeatStatus struct {
	Availability string                `json:"availability"`
	Reason       string                `json:"reason,omitempty"`
	Since        string                `json:"since,omitempty"`
	Wakes        *int                  `json:"wakes,omitempty"`
	Unchanged    *int                  `json:"unchanged,omitempty"`
	WouldWait    *int                  `json:"wouldWait,omitempty"`
	ReplayFirst  string                `json:"replayFirst,omitempty"`
	ReplayMax    string                `json:"replayMax,omitempty"`
	Days         []state.IdleRepeatDay `json:"days,omitempty"`
}

// idleRepeatRead is idle-repeat.json as status read it.
type idleRepeatRead struct {
	Days       []state.IdleRepeatDay
	Unreadable bool
}

func loadIdleRepeatRead(stateDir string) idleRepeatRead {
	r, err := state.LoadIdleRepeat(stateDir)
	if err != nil {
		return idleRepeatRead{Unreadable: true}
	}
	return idleRepeatRead{Days: r.Days}
}

func describeIdleRepeat(in idleRepeatRead) *idleRepeatStatus {
	if in.Unreadable {
		return &idleRepeatStatus{Availability: "unavailable", Reason: "record_unreadable"}
	}
	var wakes, unchanged, wouldWait int
	for _, d := range in.Days {
		wakes += d.Wakes
		unchanged += d.Unchanged
		wouldWait += d.WouldWait
	}
	if wakes == 0 {
		return nil
	}
	return &idleRepeatStatus{Availability: "recorded", Since: in.Days[0].Day, Wakes: &wakes, Unchanged: &unchanged, WouldWait: &wouldWait,
		ReplayFirst: config.DefaultIdleSpacingFirst.String(), ReplayMax: config.DefaultIdleSpacingMax.String(), Days: in.Days}
}

func describeIdleSpacing(st state.File, p config.Progress, whileOff idleRepeatRead) idleSpacingStatus {
	out := idleSpacingStatus{SpacedTotal: st.IdleSpacedTotal(), Days: st.IdleSpacedDays}
	first, max := p.IdleSpacingWaits()
	if max <= 0 {
		// Only while off: with the rule on, its own counts are the record.
		out.WhileOff = describeIdleRepeat(whileOff)
		return out
	}
	out.Enabled, out.First, out.Max, out.HoldAfter = true, first.String(), max.String(), p.IdleSpacingHoldAfter()
	if r := st.IdleSpacing; r != nil && !r.LastWakeAt.IsZero() {
		at := r.LastWakeAt
		out.Unchanged, out.LastWakeAt = r.Unchanged, &at
		if r.Wait != "" && !r.WaitUntil.IsZero() {
			next := r.WaitUntil
			out.NextIdleWakeAt, out.Wait = &next, r.Wait
		}
	}
	return out
}

// idleRepeatText is what status prints for WhileOff.
func idleRepeatText(r *idleRepeatStatus) string {
	if r.Availability != "recorded" {
		return "the record of idle wakes (" + state.IdleRepeatFileName + ") cannot be read or is not this build's; nothing is counted until it is removed"
	}
	text := fmt.Sprintf("of %d idle wake(s) counted while idle spacing was off, on UTC days since %s, %d followed one that changed nothing looptender watches", *r.Wakes, r.Since, *r.Unchanged)
	if *r.Unchanged == 0 {
		return text
	}
	return text + fmt.Sprintf("; progress.idle_spacing at its defaults (first %s, max %s) would have made %d of them wait (an estimate; none was withheld)", r.ReplayFirst, r.ReplayMax, *r.WouldWait)
}

func printIdleSpacing(w io.Writer, s idleSpacingStatus, now time.Time) {
	if !s.Enabled {
		// One line, whatever is on record.
		var parts []string
		if s.WhileOff != nil {
			parts = append(parts, idleRepeatText(s.WhileOff))
		}
		if s.SpacedTotal > 0 {
			parts = append(parts, fmt.Sprintf("%d idle wake(s) were spaced while it was on (history)", s.SpacedTotal))
		}
		if len(parts) > 0 {
			fmt.Fprintf(w, "idle spacing: off; %s\n", strings.Join(parts, "; "))
		}
		return
	}
	fmt.Fprintf(w, "idle spacing: on (first %s, max %s", s.First, s.Max)
	if s.HoldAfter > 0 {
		fmt.Fprintf(w, ", holds for a person after %d unchanged idle wake(s) in a row", s.HoldAfter)
	}
	fmt.Fprintf(w, "); %d idle wake(s) spaced on record", s.SpacedTotal)
	switch {
	case s.LastWakeAt == nil:
		fmt.Fprint(w, "; no idle wake on record, so the next is not spaced")
	case s.NextIdleWakeAt != nil:
		fmt.Fprintf(w, "; next idle wake due %s (%s: %d idle wake(s) in a row changed nothing looptender watches)", when(*s.NextIdleWakeAt), s.Wait, s.Unchanged+1)
		if !now.Before(*s.NextIdleWakeAt) {
			fmt.Fprint(w, "; now passed, the next check decides")
		}
	default:
		fmt.Fprintf(w, "; last idle wake %s; not waiting", when(*s.LastWakeAt))
	}
	fmt.Fprintln(w)
}
