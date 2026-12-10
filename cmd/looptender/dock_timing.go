package main

import (
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/timing"
)

type dockTimingView struct {
	Switch            string             `json:"switch"`
	Own               string             `json:"own"`
	Active            bool               `json:"active"`
	ReservePercent    float64            `json:"reservePercent"`
	Reserve           string             `json:"reserve"`
	Preview           *dockTimingPreview `json:"preview,omitempty"`
	Changes           []timingChangeView `json:"changes"`
	ChangesUnreadable bool               `json:"changesUnreadable,omitempty"`
}

type dockTimingPreview struct {
	CantTell  string   `json:"cantTell,omitempty"`
	Hours     int      `json:"hours"`
	Up        int      `json:"up"`
	Down      int      `json:"down"`
	Back      int      `json:"back"`
	StepHours int      `json:"stepHours"`
	Now       string   `json:"now,omitempty"`
	Partial   bool     `json:"partial,omitempty"`
	Caveats   []string `json:"caveats"`
}

const dockTimingPreviewSince = 7 * 24 * time.Hour

var dockTimingCantTell = map[string]string{
	timing.PreviewNoSteps:         "No steps are configured, so there is nothing to step between.",
	timing.PreviewCeilingNotAStep: "The ceiling is not one of the steps.",
	timing.PreviewNoWindows:       "No windows are named.",
	timing.PreviewNoReading:       "No reading of a named window is recorded yet.",
}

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
