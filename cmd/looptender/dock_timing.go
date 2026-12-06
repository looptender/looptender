package main

import (
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/timing"
)

// dockTimingView is a loop's usage-aware timing on its page: the owner's
// device-wide switch, the loop's own setting, its reserve, the U12 preview
// as counts, and the recent recorded changes. It is built from the same
// records as looptender timing show and timing preview; reading it probes
// nothing and writes nothing. Absent for a loop with no loop.timing section.
type dockTimingView struct {
	Switch string `json:"switch"` // on, off or unreadable: the owner's switch on this device
	Own    string `json:"own"`    // on or off: the loop's own loop.timing.enabled
	Active bool   `json:"active"` // timing acts for the loop now
	// ReservePercent is loop.timing.reserve as a whole-number percentage
	// when it is one, for the slider; Reserve is its words, "15%".
	ReservePercent float64            `json:"reservePercent"`
	Reserve        string             `json:"reserve"`
	Preview        *dockTimingPreview `json:"preview,omitempty"`
	// Changes are the recent recorded changes, newest first, by kind of
	// caller; ChangesUnreadable: the loop's reserve record could not be read.
	Changes           []timingChangeView `json:"changes"`
	ChangesUnreadable bool               `json:"changesUnreadable,omitempty"`
}

// dockTimingPreview is the U12 preview of the last week as numbers. Caveats
// are short sentences for a tooltip; they name no route.
type dockTimingPreview struct {
	CantTell string `json:"cantTell,omitempty"` // a fixed reason: the preview says nothing
	// Hours is how much of the week the readings let it replay.
	Hours int `json:"hours"`
	Up    int `json:"up"`
	Down  int `json:"down"`
	Back  int `json:"back"`
	// StepHours is the time it would have spent off the first route.
	StepHours int `json:"stepHours"`
	// Now is what it would do at the next boundary: stay, up, down or back.
	Now string `json:"now,omitempty"`
	// Partial: some moves or part of the period cannot be told exactly.
	Partial bool     `json:"partial,omitempty"`
	Caveats []string `json:"caveats"`
}

// dockTimingPreviewSince is the period the panel previews.
const dockTimingPreviewSince = 7 * 24 * time.Hour

var dockTimingCantTell = map[string]string{
	timing.PreviewNoSteps:         "No steps are configured, so there is nothing to step between.",
	timing.PreviewCeilingNotAStep: "The ceiling is not one of the steps.",
	timing.PreviewNoWindows:       "No windows are named.",
	timing.PreviewNoReading:       "No reading of a named window is recorded yet.",
}

// dockTimingOf builds the view for cfg, with the switch as read at path.
// reg is the loop's health registry, nil when it could not be read.
func dockTimingOf(cfg *config.Config, reg *health.Registry, sw config.TimingSwitch, swErr error, now time.Time) *dockTimingView {
	l := cfg.Loop
	if l.Timing == nil {
		return nil
	}
	v := &dockTimingView{Switch: timingSwitchState(sw, swErr), Own: "off", Active: l.TimingActive(),
		ReservePercent: l.Timing.Reserve * 100, Reserve: config.ReservePercent(l.Timing.Reserve)}
	if l.TimingOn() {
		v.Own = "on"
	}
	r, err := config.LoadTimingReserveChanges(l.StateDir)
	v.ChangesUnreadable = err != nil
	var history []config.TimingSwitchChange
	if swErr == nil {
		history = sw.History
	}
	v.Changes = timingChangesOf(history, r.Changes, timingChangeLimit)
	if v.Changes == nil {
		v.Changes = []timingChangeView{}
	}
	if reg != nil {
		v.Preview = dockTimingPreviewOf(cfg, reg, now)
	}
	return v
}

func dockTimingPreviewOf(cfg *config.Config, reg *health.Registry, now time.Time) *dockTimingPreview {
	out := timingPreviewOf(cfg, reg, now, dockTimingPreviewSince)
	p := &dockTimingPreview{Caveats: []string{
		"From recorded readings only, as if timing had been on, on the first route, with nothing holding the loop.",
		"Readings are dropped at each reset, so only each window's current instance is replayed.",
	}}
	if !cfg.Loop.TimingActive() {
		p.Caveats = append(p.Caveats, "With timing off, readings are sparser than timing would take, so a step up can be missed.")
	}
	if out.CantTell != "" {
		p.CantTell = out.CantTell
		p.Caveats = append([]string{dockTimingCantTell[out.CantTell]}, p.Caveats...)
		return p
	}
	if out.From != nil {
		p.Hours = int(out.To.Sub(*out.From) / time.Hour)
	}
	var step time.Duration
	for _, m := range out.Moves {
		switch m.Action {
		case timing.Up:
			p.Up++
		case timing.Down:
			p.Down++
		case timing.Back:
			p.Back++
		}
		if m.Action != timing.Back {
			until := out.To
			if m.Until != nil {
				until = *m.Until
			}
			step += until.Sub(m.At)
		}
		if len(m.Unknown) > 0 {
			p.Partial = true
		}
	}
	p.StepHours = int(step / time.Hour)
	if out.Now != nil {
		p.Now = out.Now.Action
	}
	if len(out.Gaps) > 0 {
		p.Partial = true
		p.Caveats = append(p.Caveats, "Part of the week has no kept reading of a named window; moves there can't be told.")
	}
	return p
}
