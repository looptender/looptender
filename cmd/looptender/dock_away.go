package main

import (
	"time"

	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

const (
	dockLeftLimit       = "usage_limit"
	dockLeftSignIn      = "sign_in"
	dockLeftOverload    = "overloaded"
	dockLeftNetwork     = "network"
	dockLeftError       = "other_error"
	dockLeftCommand     = "command"
	dockLeftTiming      = "timing"
	dockLeftUnknown     = "not_recorded"
	dockLeftNotKept     = "not_retained"
	dockReturnOn        = "on"
	dockReturnOff       = "off"
	dockReturnStopped   = "stopped"
	dockReturnNoHandoff = "no_handoff"
	dockReturnTiming    = "timing"
)

type dockDeparture struct {
	Position     int        `json:"position"`
	Route        string     `json:"route"`
	How          string     `json:"how"`
	At           *time.Time `json:"at,omitempty"`
	ResetsAt     *time.Time `json:"resetsAt,omitempty"`
	ResetPassed  bool       `json:"resetPassed"`
	ResetFar     bool       `json:"resetFar,omitempty"`
	Text         dockText   `json:"text"`
	Others       dockText   `json:"others"`
	loop         string
	key          string
	expired      bool
	expiredNote  string
	loopInactive bool
}

func (d dockDeparture) atLimit() bool { return d.How == dockLeftLimit && !d.ResetPassed && !d.expired }

type dockAway struct {
	Choice        int             `json:"choice"`
	Since         *time.Time      `json:"since,omitempty"`
	How           string          `json:"how"`
	Return        string          `json:"return"`
	LastReturnTry *time.Time      `json:"lastReturnTry,omitempty"`
	Departures    []dockDeparture `json:"departures"`
	Short         dockText        `json:"short"`
	Why           dockText        `json:"why"`
	Picker        string          `json:"picker"`
	timing        *state.TimingMove
	timingLeft    bool
}

type dockMove struct {
	at         time.Time
	from, to   string
	how        string
	fromFirst  bool
	isHandoff  bool
	errorClass string
}

func dockMoves(tl *timelineReport) []dockMove {
	var out []dockMove
	if tl == nil {
		return out
	}
	for _, e := range tl.Events {
		r := e.Incident
		if r == nil || r.DryRun || r.Outcome == "dry_run" {
			continue
		}
		from, to := r.TargetKey, r.TargetKeyAfter
		if from == "" || to == "" || from == "unavailable" || to == "unavailable" || from == to {
			continue
		}
		m := dockMove{at: e.At, from: from, to: to}
		switch {
		case r.Kind == "retarget":
			m.how = dockLeftCommand
		case r.Kind == "tick" && (r.Cause == incident.TimingStepUp || r.Cause == incident.TimingStepDown || r.Cause == incident.TimingReturn):
			m.how = dockLeftTiming
		case r.Kind == "tick" && (r.Action == "handoff" || r.Action == "switch_back") && r.Outcome == "succeeded":
			m.isHandoff = r.Action == "handoff"
			m.errorClass = r.Observation.ErrorClass
			switch r.Observation.ErrorClass {
			case "rate_limit":
				m.how = dockLeftLimit
			case "auth":
				m.how = dockLeftSignIn
			case "overloaded":
				m.how = dockLeftOverload
			case "network":
				m.how = dockLeftNetwork
			default:
				m.how = dockLeftError
			}
		default:
			continue
		}
		out = append(out, m)
	}
	return out
}

func dockAwayOf(st *statusOut, chain *dockChainInput, entries []dockChainEntry, tl *timelineReport, now time.Time) *dockAway {
	if st == nil || !st.TargetConfigured || st.Target == state.Primary || chain == nil {
		return nil
	}
	a := &dockAway{Return: dockReturnOff, Departures: []dockDeparture{}}
	if tr := st.State.Timing; st.State.TargetSetBy == state.SetByTiming && tr != nil && tr.LastMove != nil && tr.LastMove.To == st.Target {
		return dockTimingAway(a, st, chain, entries, now)
	}
	position := map[string]int{incident.TargetKey(state.Primary): 0}
	for i, cand := range chain.Candidates {
		position[incident.TargetKey(cand.ID)] = i + 1
		if cand.ID == st.Target {
			a.Choice = i + 2
		}
	}
	routeKey := func(pos int) string {
		for _, e := range entries {
			if e.Position == pos {
				return e.Route
			}
		}
		return ""
	}
	switch {
	case !chain.SwitchBack:
	case st.TakeoverBriefs.SwitchBackStopped:
		a.Return = dockReturnStopped
	case st.State.LastHandoffAt.IsZero():
		a.Return = dockReturnNoHandoff
	default:
		a.Return = dockReturnOn
	}
	if t := st.State.LastSwitchBackTry; !t.IsZero() {
		a.LastReturnTry = &t
	}

	moves := dockMoves(tl)
	firstKey := incident.TargetKey(state.Primary)
	newestFromFirst := -1
	for i, m := range moves {
		if m.from == firstKey && m.isHandoff {
			newestFromFirst = i
		}
	}
	cur := incident.TargetKey(st.Target)
	found := map[int]bool{}
	for i := len(moves) - 1; i >= 0 && cur != firstKey; i-- {
		m := moves[i]
		if m.to != cur {
			continue
		}
		pos, known := position[m.from]
		if !known || found[pos] {
			break
		}
		at := m.at
		if a.Since == nil {
			a.Since = &at
		}
		d := dockDeparture{Position: pos, Route: routeKey(pos), How: m.how, At: &at}
		if pos == 0 && m.isHandoff && m.how == dockLeftLimit && i == newestFromFirst {
			if r := st.State.PrimaryResetsAt; !r.IsZero() && !st.State.LastHandoffAt.IsZero() && !at.After(st.State.LastHandoffAt) {
				if dockSaneReset(now, &r) {
					d.ResetsAt, d.ResetPassed = &r, !now.Before(r)
				} else {
					d.ResetFar = true
				}
			}
		}
		if d.How == dockLeftLimit && !d.ResetPassed {
			var entry *dockChainEntry
			if pos >= 0 && pos < len(entries) {
				entry = &entries[pos]
			}
			var usage dockUsageTarget
			var probeOK bool
			var probeAt *time.Time
			if entry != nil {
				usage, probeOK, probeAt = entry.Usage, entry.probeOK, entry.ProbedAt
			}
			if expired, note := dockDepartureExpired(d, usage, probeOK, probeAt, now, 0); expired {
				d.expired, d.expiredNote = true, note
			}
		}
		found[pos] = true
		a.Departures = append(a.Departures, d)
		cur = m.from
	}
	if cur != firstKey {
		how := dockLeftUnknown
		if tl != nil && (len(moves) > 0 || tl.Filter.ReachesPrunedHistory || timelineDropped(tl)) {
			how = dockLeftNotKept
		}
		a.Departures = append(a.Departures, dockDeparture{Position: 0, Route: routeKey(0), How: how})
	}
	for i := range a.Departures {
		if a.Departures[i].Position == 0 {
			a.How = a.Departures[i].How
		}
	}
	a.finish(now)
	return a
}

func timelineDropped(tl *timelineReport) bool {
	for _, s := range tl.Sources {
		if s.Source == incident.FileName && s.Dropped > 0 {
			return true
		}
	}
	return false
}

func (a *dockAway) finish(now time.Time) {
	a.Picker = "on its " + dockOrdinal(a.Choice) + " route"
	a.Short = txt("On its " + dockOrdinal(a.Choice) + " route")
	if a.Since != nil {
		a.Short = txt(a.Short, " since ", tm(*a.Since, "date"))
	}
	var first dockDeparture
	for _, d := range a.Departures {
		if d.Position == 0 {
			first = d
		}
	}
	if first.How == dockLeftLimit {
		a.Picker += " after a usage limit"
	}
	switch first.How {
	case dockLeftLimit:
		switch {
		case first.ResetFar:
			a.Why = txt("First choice hit a usage limit; the reported reset is more than a year away")
		case first.ResetsAt == nil:
			a.Why = txt("First choice hit a usage limit; no reset time was reported")
		case first.ResetPassed:
			a.Why = txt("First choice hit a usage limit; its reported reset, ", tm(*first.ResetsAt, "date"), ", has passed")
		default:
			a.Why = txt("First choice at a usage limit until ", tm(*first.ResetsAt, "date"))
		}
	case dockLeftSignIn:
		a.Why = txt("First choice left after its sign-in failed")
	case dockLeftOverload:
		a.Why = txt("First choice left while its provider was overloaded")
	case dockLeftNetwork:
		a.Why = txt("First choice left when it could not be reached")
	case dockLeftError:
		a.Why = txt("First choice left after an error")
	case dockLeftCommand:
		a.Why = txt("Moved off its first choice by a command")
	case dockLeftTiming:
		a.Why = a.timingWhy()
	case dockLeftNotKept:
		a.Why = txt("The record of why it left its first choice is no longer retained")
	default:
		a.Why = txt("Why it left its first choice is not recorded")
	}
	for i := range a.Departures {
		a.Departures[i].Text = a.departureText(a.Departures[i], "", now)
	}
}

func (a *dockAway) departureText(d dockDeparture, subject string, now time.Time) dockText {
	who, moved := "The loop", "the loop moved on"
	if subject != "" {
		who, moved = subject, "moved on"
	}
	on := func() dockText {
		if d.At == nil {
			return txt()
		}
		return txt(" on ", tm(*d.At, "date"))
	}
	var s dockText
	switch d.How {
	case dockLeftLimit:
		if subject != "" {
			s = txt(subject+" hit a usage limit here", on(), ", and moved on.")
		} else {
			s = txt("Hit a usage limit here", on(), ", and the loop moved on.")
		}
	case dockLeftSignIn:
		s = txt("Sign-in failed here", on(), ", and "+moved+".")
		if subject != "" {
			s = txt(subject+": sign-in failed here", on(), ", and it moved on.")
		}
	case dockLeftOverload:
		s = txt("The provider was overloaded here", on(), ", and "+moved+".")
		if subject != "" {
			s = txt(subject+": the provider was overloaded here", on(), ", and it moved on.")
		}
	case dockLeftNetwork:
		s = txt("Could not be reached here", on(), ", and "+moved+".")
		if subject != "" {
			s = txt(subject+": could not be reached here", on(), ", and it moved on.")
		}
	case dockLeftError:
		s = txt("Failed here", on(), ", and "+moved+".")
		if subject != "" {
			s = txt(subject+": failed here", on(), ", and it moved on.")
		}
	case dockLeftCommand:
		s = txt(who+" was pointed at another route by a command", on(), ".")
	case dockLeftTiming:
		return a.timingDeparture(d, who, on())
	case dockLeftNotKept:
		s = txt("The record of why " + lowerFirst(who) + " left this route is no longer retained.")
	default:
		s = txt("Why " + lowerFirst(who) + " left this route is not recorded.")
	}
	if d.How == dockLeftLimit && d.Position == 0 {
		switch {
		case d.ResetFar:
			s = txt(s, " The provider reported a reset more than a year away; it is not shown.")
		case d.ResetsAt == nil:
			s = txt(s, " The provider reported no reset time.")
		case d.ResetPassed:
			s = txt(s, " The reset the provider reported, ", tm(*d.ResetsAt, "datetime"), ", has passed.")
		default:
			s = txt(s, " The provider reported a reset for ", tm(*d.ResetsAt, "datetime"), " (in "+dockSpan(d.ResetsAt.Sub(now))+").")
		}
	}
	if d.How == dockLeftLimit && d.expired && d.expiredNote != "" {
		s = txt(s, " "+d.expiredNote)
	}
	if d.Position != 0 {
		return s
	}
	forWhom := "this loop"
	if subject != "" {
		forWhom = subject
	}
	switch a.Return {
	case dockReturnOff:
		s = txt(s, " looptender will not return by itself: returning is switched off for "+forWhom+".")
	case dockReturnStopped:
		s = txt(s, " looptender has stopped trying to return, after its attempts were refused.")
	case dockReturnNoHandoff:
		if d.How == dockLeftCommand {
			s = txt(s, " looptender will not return by itself: the loop was moved by a command.")
		} else {
			s = txt(s, " looptender will not return by itself: its state records no handoff to return from.")
		}
	default:
		switch {
		case d.How == dockLeftLimit && d.ResetsAt != nil && !d.ResetPassed:
			s = txt(s, " looptender returns after that, once a test passes.")
		case a.LastReturnTry != nil:
			s = txt(s, " A return was last tried "+dockAgo(now, *a.LastReturnTry)+".")
		default:
			s = txt(s, " No return has been tried yet.")
		}
	}
	return s
}

func lowerFirst(s string) string {
	if s == "The loop" {
		return "the loop"
	}
	return s
}

func dockTimingAway(a *dockAway, st *statusOut, chain *dockChainInput, entries []dockChainEntry, now time.Time) *dockAway {
	m := st.State.Timing.LastMove
	a.timing, a.Return, a.How = m, dockReturnTiming, dockLeftTiming
	at := m.At
	a.Since = &at
	position := map[string]int{state.Primary: 0}
	for i, cand := range chain.Candidates {
		position[cand.ID] = i + 1
		if cand.ID == st.Target {
			a.Choice = i + 2
		}
	}
	routeKey := func(pos int) string {
		for _, e := range entries {
			if e.Position == pos {
				return e.Route
			}
		}
		return ""
	}
	if pos, ok := position[m.From]; ok {
		a.Departures = append(a.Departures, dockDeparture{Position: pos, Route: routeKey(pos), How: dockLeftTiming, At: &at})
	}
	if m.From != state.Primary {
		a.Departures = append(a.Departures, dockDeparture{Position: 0, Route: routeKey(0), How: dockLeftTiming})
	}
	cfgSteps := chain.TimingSteps
	a.timingLeft = !chain.TimingOn || !containsString(cfgSteps, st.Target)
	a.finish(now)
	return a
}

func (a *dockAway) timingWhy() dockText {
	m := a.timing
	if m == nil {
		return txt("Moved off its first choice by usage-aware timing")
	}
	verb := "stepped up"
	if m.Action == "down" {
		verb = "stepped down"
	}
	s := txt("Usage-aware timing " + verb)
	if m.Window != "" && !m.ResetsAt.IsZero() {
		s = txt(s, " for the "+dockWindowName(m.Window)+" window, which resets ", tm(m.ResetsAt, "datetime"))
	}
	if a.timingLeft {
		return txt(s, "; it is no longer a timing step, so the next turn boundary returns it to its first choice")
	}
	return s
}

func (a *dockAway) timingDeparture(d dockDeparture, who string, on dockText) dockText {
	m := a.timing
	if m == nil || d.At == nil {
		return txt("Usage-aware timing moved " + lowerFirst(who) + " off this route.")
	}
	var s dockText
	switch m.Action {
	case "down":
		s = txt("Usage-aware timing stepped down from here", on, ": the "+dockWindowName(m.Window)+" window was projected to run out before its reset.")
	default:
		s = txt("Usage-aware timing stepped up from here", on, ", to use the "+dockWindowName(m.Window)+" allowance before it resets.")
	}
	if d.Position != 0 {
		return s
	}
	switch {
	case a.timingLeft:
		return txt(s, " That route is no longer a timing step: the next turn boundary returns here.")
	case !m.ResetsAt.IsZero():
		return txt(s, " Timing returns here when that window resets, ", tm(m.ResetsAt, "datetime"), ", or earlier if the readings show it running out.")
	}
	return s
}
