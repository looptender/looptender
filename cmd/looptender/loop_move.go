package main

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

type movedStatus struct {
	At               time.Time `json:"at"`
	Held             bool      `json:"held"`
	Text             string    `json:"text"`
	HoldFromTransfer bool      `json:"holdFromTransfer,omitempty"`
	ChildrenMoved    int       `json:"childrenMoved,omitempty"`
}

const (
	movedHeldText    = "Moved to its new thread. Resuming it is the one action needed."
	movedUnheldText  = "Moved to its new thread; its first check there has not run yet."
	movedHeldPhrase  = "Moved: resume to start"
	movedNoCheckText = "none yet: the target is new and has not been checked"
)

func markMoved(dir string) {
	st, err := state.Load(dir)
	ctl, cerr := control.Load(dir)
	if err != nil || cerr != nil {
		return
	}
	at, ctlAt := time.Now().UTC(), ctl.UpdatedAt
	st.MovedAt, st.MovedControlAt = &at, &ctlAt
	_ = state.Save(dir, st)
}

const handoffSlack = 5 * time.Second

func movedOf(ctl control.File, st state.File) *movedStatus {
	o := ctl.Ownership
	marked := st.MovedAt != nil && st.MovedControlAt != nil
	handoff := o != nil && o.Previous != nil && o.Previous.Status == "handed_off"
	if !(marked || handoff) || !st.CheckedAt.IsZero() || st.LastCheck != nil {
		return nil
	}
	if ctl.PendingTransfer != nil || ctl.SupersededBy != "" || ctl.Stop || ctl.Completed {
		return nil
	}
	var at time.Time
	var untouched bool
	if marked {
		at, untouched = *st.MovedAt, ctl.UpdatedAt.Equal(*st.MovedControlAt)
	} else {
		at = o.Previous.At
		untouched = !ctl.UpdatedAt.After(at.Add(handoffSlack))
	}
	m := &movedStatus{At: at, Text: movedUnheldText}
	plain := ctl.AwaitingUser && untouched && ctl.Question == nil && ctl.OpenQuestion == nil && len(ctl.BriefHold) == 0 && !ctl.EpisodeHold
	m.HoldFromTransfer = plain && marked
	if plain && ctl.Note == "" {
		m.Held, m.Text = true, movedHeldText
	}
	if c := st.ChildMove; c != nil && c.Transfer != "" && c.To == ctl.BBTarget && c.Moved > 0 {
		m.ChildrenMoved = c.Moved
		m.Text += fmt.Sprintf(" %d child thread(s) moved to the new thread.", c.Moved)
	}
	return m
}
