package main

import (
	"fmt"
	"io"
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
	// WhileOff counts the idle wakes sent while the rule was off, for the
	// days idle-repeat.json keeps. Absent when none is on record or the
	// record cannot be read. It is history and an estimate, never a
	// decision input.
	WhileOff *idleRepeatStatus `json:"whileOff,omitempty"`
}

// idleRepeatStatus is what a loop with idle spacing off was sent, from
// idle-repeat.json. Wakes are ordinary idle wakes the adapter
// accepted; Unchanged those sent with no watched fact changed since the idle
// wake before; WouldWait those of Unchanged the rule would have made wait at
// ReplayFirst and ReplayMax, its defaults. WouldWait is an estimate: it takes
// a wake that changed nothing to be one that would have changed nothing
// whenever it was sent. No wake was withheld.
type idleRepeatStatus struct {
	Since       string                `json:"since"` // first UTC day on record
	Wakes       int                   `json:"wakes"`
	Unchanged   int                   `json:"unchanged"`
	WouldWait   int                   `json:"wouldWait"`
	ReplayFirst string                `json:"replayFirst"`
	ReplayMax   string                `json:"replayMax"`
	Days        []state.IdleRepeatDay `json:"days"`
}

func describeIdleRepeat(days []state.IdleRepeatDay) *idleRepeatStatus {
	out := idleRepeatStatus{ReplayFirst: config.DefaultIdleSpacingFirst.String(), ReplayMax: config.DefaultIdleSpacingMax.String(), Days: days}
	for _, d := range days {
		out.Wakes += d.Wakes
		out.Unchanged += d.Unchanged
		out.WouldWait += d.WouldWait
	}
	if out.Wakes == 0 {
		return nil
	}
	out.Since = days[0].Day
	return &out
}

func describeIdleSpacing(st state.File, p config.Progress, whileOff []state.IdleRepeatDay) idleSpacingStatus {
	out := idleSpacingStatus{SpacedTotal: st.IdleSpacedTotal(), Days: st.IdleSpacedDays, WhileOff: describeIdleRepeat(whileOff)}
	first, max := p.IdleSpacingWaits()
	if max <= 0 {
		return out
	}
	out.Enabled, out.First, out.Max = true, first.String(), max.String()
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

// idleRepeatText is the sentence status prints for WhileOff.
func idleRepeatText(r *idleRepeatStatus) string {
	text := fmt.Sprintf("of %d idle wake(s) sent since %s, %d followed one that changed nothing looptender watches", r.Wakes, r.Since, r.Unchanged)
	if r.Unchanged == 0 {
		return text
	}
	return text + fmt.Sprintf("; progress.idle_spacing at its defaults (first %s, max %s) would have made %d of them wait (an estimate; none was withheld)", r.ReplayFirst, r.ReplayMax, r.WouldWait)
}

func printIdleSpacing(w io.Writer, s idleSpacingStatus, now time.Time) {
	if !s.Enabled {
		if s.SpacedTotal > 0 {
			fmt.Fprintf(w, "idle spacing: off; %d idle wake(s) were spaced while it was on (history)\n", s.SpacedTotal)
		}
		if r := s.WhileOff; r != nil {
			fmt.Fprintf(w, "idle spacing: off; %s\n", idleRepeatText(r))
		}
		return
	}
	fmt.Fprintf(w, "idle spacing: on (first %s, max %s); %d idle wake(s) spaced on record", s.First, s.Max, s.SpacedTotal)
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
