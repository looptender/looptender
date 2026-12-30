package config

import (
	"slices"
	"time"
)

type SwitchWindow struct {
	Route    string
	Provider string
	Model    string
	Effort   string
	From     time.Time
	Until    time.Time
}

func (w SwitchWindow) covers(route string, a Agent, now time.Time) bool {
	return w.Route == route && (a.Provider == "" || a.Provider == w.Provider) && !now.Before(w.From) && now.Before(w.Until)
}

func EffectiveAgent(route string, agent Agent, w *SwitchWindow, now time.Time) (Agent, bool) {
	if w == nil || !w.covers(route, agent, now) || (w.Model == "" && w.Effort == "") {
		return agent, true
	}
	out := agent
	if w.Model != "" {
		out = out.withModel(w.Model)
	}
	if w.Effort != "" {
		out = out.withSwitchEffort(w.Effort)
	}
	if (w.Model != "" && out.Model() != w.Model) || (w.Effort != "" && out.Effort() != w.Effort) || !out.EffortReadable() || len(out.validate("")) > 0 {
		return agent, false
	}
	return out, true
}

func (a Agent) withModel(model string) Agent {
	switch {
	case a.BB != nil:
		bb := *a.BB
		bb.Model = model
		a.BB = &bb
	case a.Claude != nil:
		claude := *a.Claude
		claude.Model = model
		a.Claude = &claude
	case a.Codex != nil:
		codex := *a.Codex
		codex.Model = model
		a.Codex = &codex
	case a.Cursor != nil:
		cursor := *a.Cursor
		cursor.Model = model
		a.Cursor = &cursor
	case a.Antigravity != nil:
		antigravity := *a.Antigravity
		antigravity.Model = model
		a.Antigravity = &antigravity
	}
	return a
}

func (a Agent) withSwitchEffort(effort string) Agent {
	switch {
	case a.BB != nil:
		bb := *a.BB
		bb.Reasoning = effort
		a.BB = &bb
	case a.Antigravity != nil:
		antigravity := *a.Antigravity
		antigravity.Effort = effort
		a.Antigravity = &antigravity
	case a.Claude != nil && slices.Contains(claudeEfforts, effort), a.Codex != nil && slices.Contains(codexEfforts, effort):
		a, _ = a.WithEffort(effort)
	}
	return a
}
