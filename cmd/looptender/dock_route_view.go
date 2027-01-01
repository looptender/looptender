package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

const (
	dockMaxLanes  = 24
	dockMaxEvents = 5
)

type dockDecision struct {
	Availability string     `json:"availability"`
	Phrase       string     `json:"phrase"`
	Cause        string     `json:"cause,omitempty"`
	At           *time.Time `json:"at,omitempty"`
	AgeSeconds   *int64     `json:"ageSeconds,omitempty"`
	Since        *time.Time `json:"since,omitempty"`
	SinceSeconds *int64     `json:"sinceSeconds,omitempty"`
	Sub          dockText   `json:"sub"`
}

type dockHoldState struct {
	State         string     `json:"state"`
	Phrase        string     `json:"phrase"`
	Since         *time.Time `json:"since,omitempty"`
	SinceEvidence string     `json:"sinceEvidence,omitempty"`
	SinceSeconds  *int64     `json:"sinceSeconds,omitempty"`
	Sub           string     `json:"sub,omitempty"`
}

type dockDevice struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Hostname string `json:"hostname,omitempty"`
	Text     string `json:"text"`
	HostText string `json:"hostText,omitempty"`
}

type dockLane struct {
	Number        int    `json:"number"`
	State         string `json:"state"`
	Phrase        string `json:"phrase"`
	Title         string `json:"title,omitempty"`
	TitleEvidence string `json:"titleEvidence"`
	Loop          string `json:"loop,omitempty"`
	LoopKey       string `json:"loopKey,omitempty"`
	Key           string `json:"key,omitempty"`
}

type dockLanes struct {
	Availability string     `json:"availability"`
	Lanes        []dockLane `json:"lanes"`
	Omitted      int        `json:"omitted"`
	Heading      string     `json:"heading"`
	Footer       string     `json:"footer,omitempty"`
	Role         string     `json:"role,omitempty"`
	Summary      string     `json:"summary,omitempty"`
}

type dockEvent struct {
	At          time.Time  `json:"at"`
	AgeSeconds  int64      `json:"ageSeconds"`
	Tone        string     `json:"tone"`
	Phrase      string     `json:"phrase"`
	Detail      string     `json:"detail,omitempty"`
	Folded      uint64     `json:"folded,omitempty"`
	FoldedSince *time.Time `json:"foldedSince,omitempty"`
	When        dockText   `json:"when"`
	FoldedText  dockText   `json:"foldedText,omitempty"`
}

type dockEvents struct {
	Availability string      `json:"availability"`
	Events       []dockEvent `json:"events"`
	Retained     int         `json:"retained"`
	Pruned       bool        `json:"pruned"`
	Footer       string      `json:"footer,omitempty"`
}

var dockReasons = map[string]string{
	"disabled":                  "the loop is off",
	"paused":                    "the loop is paused",
	"awaiting_user":             "the loop is held for a person",
	"completed":                 "the loop is finished",
	"stop":                      "a stop is requested",
	"idle":                      "the session was idle",
	"active":                    "the session was working",
	"retrying":                  "the provider was retrying the turn",
	"retry_unverified":          "the provider's retry state was unverified",
	"retry_silent":              "the provider's retry went silent",
	"handoff_deferred":          "a move to another route was put off for lack of time",
	"deadline":                  "its deadline was reached",
	"send_limit":                "its limit on messages sent was reached",
	"git_limit":                 "no progress within its time limit (Git, and lanes where they count)",
	"stall_limit":               "no progress after repeated nudges",
	incident.IdleHoldCause:      "no commit or tracked-file change seen after idle wakes in a row; untracked files are not counted",
	incident.QueueDeferredCause: "input was already queued when a nudge was due",
	incident.QueueStallCause:    "the stall countdown ended after skips for queued input",
	"stall_limit_held":          "no progress after nudges held back because the turn looked hung",
	"nudge_held":                "a nudge held back because the turn looked hung",
	"hung_wait":                 "the turn looked hung; nudges are held back",
	incident.StartRefusedCause:  "the start was refused, so nothing was sent",
	"restricted":                "the provider denied permission for this request or account",
	"refused_continue":          "the model or provider declined the turn; a continue was sent in the same session",
	"refused_wait":              "the model or provider declined the turn; waiting before a continue",
	"refusal_ask":               "the model or provider declined turn after turn; a person is asked how to proceed",
	"decline_acknowledged":      "resumed by a person after a restriction; one re-prompt",
	"limit_reset_unknown":       "rate limited with no reported reset time and no confirmed fallback; one re-prompt did not clear it",
	"limit_reset_wake":          "its usage limit reset; the session was woken once for that limit",
	"stall":                     "no progress for a while",
	"child_input":               "a lane is waiting for an answer",
	"child_busy":                "lanes are working",
	"child_error":               "lanes failed",
	"child_unverified":          "the state of its lanes could not be verified",
	"input":                     "the agent is waiting on a person",
	"limit_wait":                "a usage limit, waiting for its reset",
	"limit_no_fallback":         "a usage limit with no other route able to take over",
	"limit_failover_disabled":   "a usage limit, with automatic moves off",
	"limit_refusal_unrecovered": "a usage limit, with no move while a refusal is unrecovered",
	"timing_step_up":            "usage-aware timing stepped up",
	"timing_step_down":          "usage-aware timing stepped down",
	"timing_return":             "usage-aware timing returned to the first route",
	"timing_repair":             "the thread was set to the route on record",
}

func dockReason(cause string) string {
	if s, ok := dockReasons[cause]; ok {
		return s
	}
	return ""
}

func dockDecisionPhrase(action, outcome string, dryRun bool, cause string) string {
	verb := dockAction(&state.Check{Action: action, Outcome: outcome, DryRun: dryRun})
	if (action == "none" || cause == incident.StartRefusedCause) && outcome == "succeeded" && !dryRun {
		verb = "Sent nothing"
	}
	if reason := dockReason(cause); reason != "" {
		return verb + ": " + reason
	}
	return verb
}

func dockLastDecision(st *statusOut, tl *timelineReport, now time.Time) dockDecision {
	d := dockDecision{Availability: "unknown", Phrase: "Unknown"}
	if st == nil || st.State.LastCheck == nil || st.State.CheckedAt.IsZero() || !st.State.LastCheck.At.Equal(st.State.CheckedAt) {
		if st != nil && st.State.CheckedAt.IsZero() {
			d.Phrase = "No check recorded"
		}
		return d
	}
	c := st.State.LastCheck
	at := c.At
	d.Availability, d.At, d.AgeSeconds, d.Cause = "known", &at, secondsSince(now, at), incident.Cause(c.Reason)
	if ticks := dockTicks(tl); len(ticks) > 0 && ticks[len(ticks)-1].CheckStartedAt.Equal(at) {
		last := ticks[len(ticks)-1]
		d.Cause = last.Cause
		var since time.Time
		if last.Collapsed != nil && last.Collapsed.Count > 0 {
			since = last.Collapsed.FirstAt
		}
		if len(ticks) > 1 && sameResult(ticks[len(ticks)-2], last) {
			since = ticks[len(ticks)-2].CheckStartedAt
		}
		if !since.IsZero() && since.Before(at) {
			d.Since, d.SinceSeconds = &since, secondsSince(now, since)
		}
	}
	d.Phrase = dockDecisionPhrase(c.Action, c.Outcome, c.DryRun, d.Cause)
	d.Sub = txt(dockAgo(now, at))
	if d.Since != nil {
		d.Sub = txt(d.Sub, " \u00B7 this result since ", tm(*d.Since, "clock"))
	}
	return d
}

func sameResult(a, b incident.Record) bool {
	if a.Returned != nil || b.Returned != nil {
		return false
	}
	return a.Action == b.Action && a.Cause == b.Cause && a.Outcome == b.Outcome && a.DryRun == b.DryRun && a.TargetKey == b.TargetKey
}

func dockTicks(tl *timelineReport) []incident.Record {
	var out []incident.Record
	if tl == nil {
		return out
	}
	for _, e := range tl.Events {
		if e.Incident != nil && e.Incident.Kind == "tick" {
			out = append(out, *e.Incident)
		}
	}
	return out
}

func dockFlagSince(tl *timelineReport, flag func(*incident.Controls) bool) (incident.Record, bool) {
	if tl == nil {
		return incident.Record{}, false
	}
	for i := len(tl.Events) - 1; i >= 0; i-- {
		r := tl.Events[i].Incident
		if r == nil || r.ControlAfter == nil {
			continue
		}
		if !flag(r.ControlAfter) {
			return incident.Record{}, false
		}
		if r.ControlBefore == nil || flag(r.ControlBefore) {
			continue
		}
		return *r, true
	}
	return incident.Record{}, false
}

func dockRecordTime(r incident.Record) time.Time {
	if c := r.ControlChange; c != nil && !c.SaveObservedAt.IsZero() {
		return c.SaveObservedAt
	}
	return r.CheckStartedAt
}

func dockCurrentHold(c *clientControls, updatedAt time.Time, tl *timelineReport, now time.Time) dockHoldState {
	if c == nil {
		return dockHoldState{State: "unknown", Phrase: "Unknown"}
	}
	var parts []string
	var flag func(*incident.Controls) bool
	add := func(set bool, phrase string, f func(*incident.Controls) bool) {
		if !set {
			return
		}
		parts = append(parts, phrase)
		if flag == nil {
			flag = f
		}
	}
	add(c.Stop, "stop requested", func(x *incident.Controls) bool { return x.Stop })
	add(c.Completed, "finished", func(x *incident.Controls) bool { return x.Completed })
	add(c.AwaitingUser, "held for a person", func(x *incident.Controls) bool { return x.AwaitingUser })
	add(c.Paused, "paused", func(x *incident.Controls) bool { return x.Paused })
	if len(parts) == 0 {
		return dockHoldState{State: "none", Phrase: "None"}
	}
	phrase := strings.Join(parts, ", ")
	h := dockHoldState{State: "held", Phrase: strings.ToUpper(phrase[:1]) + phrase[1:]}
	if r, ok := dockFlagSince(tl, flag); ok {
		at := dockRecordTime(r)
		h.Since, h.SinceEvidence, h.SinceSeconds = &at, "hold_recorded", secondsSince(now, at)
		h.Sub = "for " + dockSpan(now.Sub(at))
	} else if !updatedAt.IsZero() {
		at := updatedAt
		h.Since, h.SinceEvidence, h.SinceSeconds = &at, "control_changed", secondsSince(now, at)
		h.Sub = "for at least " + dockSpan(now.Sub(at))
	} else {
		h.Sub = "since an unknown time"
	}
	return h
}

func dockHoldFromTimeline(tl *timelineReport) *dockHold {
	r, ok := dockFlagSince(tl, func(x *incident.Controls) bool { return x.AwaitingUser })
	if !ok {
		return nil
	}
	h := &dockHold{At: dockRecordTime(r), Cause: r.Cause}
	if c := r.ControlChange; c != nil {
		h.Cause, h.Marked, h.Caller = "", c.Operation == "await-user" || awaitRequestedOperation(c.Operation), c.Caller
		h.Requested = awaitRequestedOperation(c.Operation)
	}
	return h
}

func dockHeldBy(tl *timelineReport, flag func(*incident.Controls) bool) string {
	r, ok := dockFlagSince(tl, flag)
	if !ok || r.ControlChange == nil {
		return "unknown"
	}
	return dockBy(r.ControlChange.Caller)
}

func dockDeviceOf(st *statusOut, hostname string, identifiers bool, now time.Time) dockDevice {
	d := dockDevice{Name: "This computer", Role: "Holds this loop's records; no check is recorded here"}
	if st == nil {
		d.Role = "Holds this loop's registration; its records could not be read"
	} else if t := st.State.CheckedAt; !t.IsZero() {
		d.Role = "The loop's last check ran here, " + dockAgo(now, t)
	}
	d.Text = d.Name + " \u00B7 " + d.Role
	if identifiers && hostname != "" {
		d.Hostname = clip(hostname, dockMaxText)
		d.HostText = d.Hostname + " (this computer) \u00B7 " + d.Role
	}
	return d
}

func dockLaneList(r runsLoop, known bool, identifiers bool, current bool, titles *state.LaneTitles, now time.Time) dockLanes {
	c := dockChildWork(r, known)
	out := dockLanes{Availability: c.Availability, Lanes: []dockLane{}, Heading: "This loop's lanes"}
	if out.Availability != "current" && out.Availability != "held" && out.Availability != "before_hold" {
		return out
	}
	byKey := map[string]string{}
	if titles != nil && c.CheckedAt != nil && titles.CheckedAt.Equal(*c.CheckedAt) {
		for _, t := range titles.Titles {
			byKey[t.Key] = t.Title
		}
	}
	rank := map[string]int{"awaiting_input": 0, "error": 1, "active": 2}
	children := append([]runsChild{}, r.Blocker.Children...)
	for i := 1; i < len(children); i++ {
		for j := i; j > 0 && rank[children[j].Status] < rank[children[j-1].Status]; j-- {
			children[j], children[j-1] = children[j-1], children[j]
		}
	}
	for i, child := range children {
		if len(out.Lanes) >= dockMaxLanes {
			out.Omitted++
			continue
		}
		l := dockLane{Number: i + 1, TitleEvidence: "not_recorded"}
		switch child.Status {
		case "active":
			l.State, l.Phrase = "working", "Working"
		case "awaiting_input":
			l.State, l.Phrase = "waiting", "Waiting for an answer"
		case "error":
			l.State, l.Phrase = "failed", "Failed"
		default:
			l.State, l.Phrase = "unknown", "Unknown"
		}
		if c.Availability == "before_hold" && l.State != "unknown" {
			l.Phrase = map[string]string{"working": "Was working", "waiting": "Was waiting for an answer", "failed": "Had failed"}[l.State]
		}
		if s := child.Supervised; s.Availability == recordRecorded && s.RegistrationID != "" {
			l.Loop, l.LoopKey = clip(s.Loop, dockMaxText), dockKey(s.RegistrationID)
		}
		key := strings.TrimPrefix(child.Ref, "child:")
		if identifiers {
			l.Key = key
		}
		if title, ok := byKey[key]; ok {
			l.TitleEvidence = "withheld"
			if identifiers {
				l.Title, l.TitleEvidence = clip(title, dockMaxText), "recorded"
			}
		}
		out.Lanes = append(out.Lanes, l)
	}
	out.Omitted += r.Blocker.OmittedChildren
	if len(out.Lanes) == 0 {
		return out
	}
	counts := []string{}
	for _, x := range []struct {
		n    int
		word string
	}{{c.Working, "working"}, {c.Stuck, "waiting for an answer"}, {c.Failed, "failed"}} {
		if x.n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", x.n, x.word))
		}
	}
	when := "listed "
	if c.Availability == "held" {
		when = "as of the check that held it, "
	}
	if c.CheckedAt != nil {
		when += dockAgo(now, *c.CheckedAt)
	} else {
		when += "at an unknown time"
	}
	if c.Availability == "before_hold" {
		when = dockBeforeHold(r.Blocker) + "; not current"
	}
	out.Heading = "This loop's lanes \u00B7 " + strings.Join(counts, ", ") + " \u00B7 " + when
	out.Role, out.Summary = "coordinator", dockLaneSummary(c, r.Blocker.OmittedChildren, when)
	out.Footer = "looptender records each lane's state and, when BB reports one, its title, which is shown with identifiers; not which route it is on"
	if identifiers {
		out.Footer = "looptender records each lane's state and, when BB reports one, its title; not which route it is on"
	}
	if current {
		out.Footer += "; they are listed under the loop's current route"
	}
	out.Footer += "."
	if out.Omitted > 0 {
		out.Footer = dockPlural(out.Omitted, "more lane is", "more lanes are") + " not listed. " + out.Footer
	}
	return out
}

func dockLaneSummary(c dockChildren, omitted int, when string) string {
	parts := []string{}
	for _, x := range []struct {
		n    int
		word string
	}{{c.Stuck, "waiting"}, {c.Failed, "failed"}, {c.Working, "working"}, {omitted, "more not itemized"}} {
		if x.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", x.n, x.word))
		}
	}
	if c.Availability == "held" || c.Availability == "before_hold" {
		parts = append(parts, when)
	}
	return strings.Join(parts, " \u00B7 ")
}

func dockEffort(a config.Agent) string {
	return clip(a.Effort(), 40)
}

type dockRouteNames map[string]string

func dockRouteNamesOf(chain *dockChainInput) dockRouteNames {
	names := dockRouteNames{}
	if chain == nil {
		return names
	}
	for _, cand := range append([]config.Candidate{chain.Primary}, chain.Candidates...) {
		ref := refOf(cand.Agent)
		title := dockRouteTitle(dockTool(ref.Adapter), ref.Model)
		if acct := dockTitleAccount(title, ref.Group, ref.Provider); acct != "" {
			title += " on " + acct
		}
		names[incident.TargetKey(cand.ID)] = clip(title, dockMaxText)
	}
	return names
}

func (n dockRouteNames) of(key string) string {
	if s, ok := n[key]; ok && s != "" {
		return s
	}
	return "a route no longer in its configuration"
}

func dockRecentEvents(tl *timelineReport, names dockRouteNames, now time.Time) dockEvents {
	out := dockEvents{Availability: "unknown", Events: []dockEvent{}}
	if tl == nil {
		return out
	}
	for _, s := range tl.Sources {
		if s.Source == incident.FileName && s.Availability == "unavailable" {
			return out
		}
		out.Pruned = out.Pruned || s.Dropped > 0
	}
	out.Pruned = out.Pruned || tl.Filter.ReachesPrunedHistory
	out.Retained = len(tl.Events) + tl.Omitted
	out.Availability = "none_recorded"
	var run *incident.Record
	for i := len(tl.Events) - 1; i >= 0; i-- {
		e := tl.Events[i]
		if r := e.Incident; r != nil && r.Kind == "tick" && run != nil && sameResult(*r, *run) && r.Collapsed == nil {
			last := &out.Events[len(out.Events)-1]
			at := e.At
			last.Folded, last.FoldedSince = last.Folded+1, &at
			last.FoldedText = dockFoldedText(last.Folded, at)
			run = nil
			continue
		}
		if len(out.Events) >= dockMaxEvents {
			break
		}
		run = nil
		ev := dockEvent{At: e.At, AgeSeconds: *secondsSince(now, e.At), Tone: "routine", When: txt(tm(e.At, "clock"))}
		switch {
		case e.Incident != nil:
			dockWordIncident(&ev, *e.Incident, names)
			if e.Incident.Kind == "tick" && e.Incident.Action == "none" {
				run = e.Incident
			}
		case e.Delivery != nil:
			dockWordDelivery(&ev, *e.Delivery)
		default:
			continue
		}
		out.Events = append(out.Events, ev)
		out.Availability = "known"
	}
	if len(out.Events) > 0 {
		entries := "events."
		if out.Retained == 1 {
			entries = "event."
		}
		out.Footer = fmt.Sprintf("Showing the newest %d of %d %s", len(out.Events), out.Retained, entries)
		if out.Pruned {
			out.Footer += " Older ones are no longer kept."
		}
	}
	return out
}

func dockFoldedText(n uint64, since time.Time) dockText {
	checks := "more checks"
	if n == 1 {
		checks = "more check"
	}
	return txt(fmt.Sprintf("%d %s with this result since ", n, checks), tm(since, "clock"))
}

func dockWordIncident(ev *dockEvent, r incident.Record, names dockRouteNames) {
	entered := enteredTimelineHold(r.ControlBefore, r.ControlAfter)
	switch r.Kind {
	case "tick":
		ev.Phrase = dockDecisionPhrase(r.Action, r.Outcome, r.DryRun, r.Cause)
		moved := r.TargetKeyAfter != r.TargetKey && r.TargetKeyAfter != "unavailable"
		switch {
		case r.Outcome == "failed":
			ev.Tone = "problem"
		case (r.Action == "handoff" || r.Action == "switch_back") && moved && !r.DryRun:
			ev.Tone, ev.Detail = "key", "to "+names.of(r.TargetKeyAfter)
		case entered && !r.DryRun:
			ev.Tone = "hold"
		case timelineLimitWait(r.Cause):
			ev.Tone = "problem"
		case r.Cause == incident.StartRefusedCause:
		case r.Action == "wake" || r.Action == "nudge" || r.Action == "reprompt":
			ev.Detail = "Delivery is not confirmed."
		}
		if timelineReturned(r) {
			why := timelineReturnReasons[r.Returned.Reason]
			if why == "" {
				why = "could not be used"
			}
			text := "Returned to " + names.of(r.TargetKey) + ", because the route it was on " + why + "."
			switch {
			case strings.HasPrefix(ev.Detail, "to "):
				text += " Then " + ev.Detail + "."
			case ev.Detail != "":
				text += " " + ev.Detail
			}
			if ev.Tone != "hold" {
				ev.Tone = "key"
			}
			ev.Detail = text
		}
		if c := r.Collapsed; c != nil && c.Count > 0 {
			first := c.FirstAt
			ev.Folded, ev.FoldedSince = c.Count, &first
			ev.FoldedText = dockFoldedText(c.Count, first)
		}
	case "control":
		ev.Tone, ev.Phrase = "key", dockControlPhrase(r)
		if entered {
			ev.Tone = "hold"
		}
		if c := r.ControlChange; c != nil && c.OwnershipChanged {
			ev.Detail = "The loop's owner changed."
		}
	case "retarget":
		ev.Tone, ev.Phrase, ev.Detail = "key", "Pointed at another route by a command", "to "+names.of(r.TargetKeyAfter)
	case "probe":
		failed := 0
		for _, p := range r.Probes.Results {
			if !p.OK {
				failed++
			}
		}
		ev.Phrase = "Fallbacks checked by hand"
		ev.Detail = fmt.Sprintf("%d passed, %d failed.", len(r.Probes.Results)-failed, failed)
		if failed > 0 {
			ev.Tone = "problem"
		}
	default:
		ev.Phrase = "A history entry of a kind this page does not know"
	}
}

func dockControlPhrase(r incident.Record) string {
	b, a := r.ControlBefore, r.ControlAfter
	if b == nil || a == nil {
		return "A control change was saved"
	}
	var parts []string
	add := func(before, after bool, set, cleared string) {
		switch {
		case !before && after:
			parts = append(parts, set)
		case before && !after:
			parts = append(parts, cleared)
		}
	}
	add(b.Enabled, a.Enabled, "turned on", "turned off")
	add(b.Stop, a.Stop, "stop requested", "stop request released")
	add(b.Paused, a.Paused, "paused", "pause released")
	add(b.AwaitingUser, a.AwaitingUser, "held for a person", "hold for a person released")
	add(b.Completed, a.Completed, "marked finished", "finished mark removed")
	if c := r.ControlChange; c != nil && len(parts) == 0 {
		switch c.Operation {
		case "panel_replace_build":
			return "The file that runs its checks was replaced with the panel's build, from the panel"
		case "panel_undo_replace_build":
			return "The file that runs its checks was restored from its backup, from the panel"
		}
	}
	if len(parts) == 0 {
		return "A control change was saved; no hold changed"
	}
	s := strings.Join(parts, ", ")
	by := " by a command"
	if c := r.ControlChange; c != nil && strings.HasPrefix(c.Operation, "panel_") {
		by = " from the panel"
	} else if c != nil && strings.HasPrefix(c.Operation, "telegram_") {
		by = " from Telegram"
	} else if c != nil && (awaitRequestedOperation(c.Operation) || completionRequestedOperation(c.Operation)) {
		by = " from a request file in the loop's folder"
	}
	return strings.ToUpper(s[:1]) + s[1:] + by
}

func dockWordDelivery(ev *dockEvent, d report.Delivery) {
	event := clip(strings.ReplaceAll(d.Event, "_", " "), 40)
	switch d.Outcome {
	case "http_accepted":
		ev.Phrase, ev.Detail = fmt.Sprintf("Report sent: %s", event), "Accepted by the receiver; whether a person saw it is not known."
	case "process_accepted":
		ev.Phrase, ev.Detail = fmt.Sprintf("Report accepted: %s", event), "Accepted by the notification command; whether a person saw it is not known."
	case "not_sent":
		ev.Phrase = fmt.Sprintf("Report not sent for lack of time: %s", event)
	default:
		ev.Tone, ev.Phrase = "problem", fmt.Sprintf("Report not confirmed: %s", event)
	}
}
