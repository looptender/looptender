package main

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/report"
)

const checkLinesNotShown = "what the connectivity check found, how many messages each check sent, replies delivered (not in this record)"

const checkColumnMax = 44

const (
	ruleEvaluated         = "evaluated"
	ruleHeldBeforeEngine  = "held_before_engine"
	ruleObservationFailed = "observation_unavailable"
	ruleEngineNotCalled   = "engine_not_called"
	ruleNotRecorded       = "not_recorded"
	ruleNotACheck         = "not_a_check"
)

type checkLine struct {
	At       time.Time      `json:"at"`
	Source   string         `json:"source"`
	Sequence uint64         `json:"sequence"`
	Build    string         `json:"build"`
	Saw      *checkSaw      `json:"saw,omitempty"`
	Did      checkDid       `json:"did"`
	Sent     *checkSent     `json:"sent,omitempty"`
	Rule     checkRule      `json:"rule"`
	Controls *checkControls `json:"controls,omitempty"`
	Route    *checkRoute    `json:"route,omitempty"`
	Counters *checkCounters `json:"counters,omitempty"`
	Folded   *checkFolded   `json:"folded,omitempty"`
}

type checkSaw struct {
	Availability    string `json:"availability"`
	Held            string `json:"held,omitempty"`
	Adapter         string `json:"adapter"`
	State           string `json:"state"`
	ErrorClass      string `json:"errorClass"`
	Retry           string `json:"retry"`
	Source          string `json:"source"`
	Category        string `json:"category"`
	ProviderCode    string `json:"providerCode"`
	HTTPStatus      *int   `json:"httpStatus,omitempty"`
	ExitCode        *int   `json:"exitCode,omitempty"`
	Queued          int    `json:"queued"`
	Background      int    `json:"background"`
	AwaitingInput   bool   `json:"awaitingInput"`
	Gone            bool   `json:"gone"`
	LanesActive     int    `json:"lanesActive"`
	LanesAwaiting   int    `json:"lanesAwaiting"`
	LanesErrored    int    `json:"lanesErrored"`
	LanesUnverified bool   `json:"lanesUnverified"`
}

type checkDid struct {
	Kind             string       `json:"kind"`
	Action           string       `json:"action,omitempty"`
	Outcome          string       `json:"outcome,omitempty"`
	Cause            string       `json:"cause,omitempty"`
	DryRun           bool         `json:"dryRun"`
	Operation        string       `json:"operation,omitempty"`
	Caller           string       `json:"caller,omitempty"`
	OwnershipChanged bool         `json:"ownershipChanged,omitempty"`
	NewEpisode       bool         `json:"newEpisode,omitempty"`
	RouteListChanged bool         `json:"routeListChanged,omitempty"`
	Refusal          string       `json:"refusal,omitempty"`
	ModelFallback    bool         `json:"modelFallback,omitempty"`
	Reason           string       `json:"reason,omitempty"`
	Signal           string       `json:"signal,omitempty"`
	Probes           []checkProbe `json:"probes,omitempty"`
	ProbesDropped    int          `json:"probesDropped,omitempty"`
}

type checkProbe struct {
	Route      string `json:"route"`
	Tier       string `json:"tier"`
	OK         bool   `json:"ok"`
	ErrorClass string `json:"errorClass"`
}

type checkSent struct {
	Action          string            `json:"action"`
	TurnRetry       string            `json:"turnRetry"`
	NewThread       bool              `json:"newThread"`
	ContextBytes    int               `json:"contextBytes"`
	Lanes           incident.LaneWork `json:"lanes"`
	LimitWaitReport string            `json:"limitWaitReport"`
	Notification    *checkDelivery    `json:"notification,omitempty"`
}

type checkDelivery struct {
	Event      string `json:"event"`
	Outcome    string `json:"outcome"`
	Attempts   int    `json:"attempts"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
}

type checkRule struct {
	Engine      string            `json:"engine"`
	Evaluations []checkEvaluation `json:"evaluations"`
	Dropped     int               `json:"dropped,omitempty"`
}

type checkEvaluation struct {
	Stage  string                  `json:"stage"`
	Action string                  `json:"action"`
	Cause  string                  `json:"cause"`
	Input  *incident.DecisionInput `json:"input,omitempty"`
}

type checkControls struct {
	Before *incident.Controls `json:"before"`
	After  *incident.Controls `json:"after"`
}

type checkRoute struct {
	Before         string `json:"before"`
	After          string `json:"after"`
	ReturnedFrom   string `json:"returnedFrom,omitempty"`
	ReturnedReason string `json:"returnedReason,omitempty"`
}

type checkCounters struct {
	Nudges    int `json:"nudges"`
	Reprompts int `json:"reprompts"`
}

type checkFolded struct {
	Count        uint64    `json:"count"`
	FirstAt      time.Time `json:"firstAt"`
	LastAt       time.Time `json:"lastAt"`
	PassedProbes int       `json:"passedProbes"`
	FailedProbes int       `json:"failedProbes"`
}

func checkLinesOf(events []timelineEntry, inputs bool) []checkLine {
	lines := make([]checkLine, 0, len(events))
	for _, e := range events {
		switch {
		case e.Incident != nil:
			lines = append(lines, incidentCheckLine(e, *e.Incident, inputs))
		case e.Delivery != nil:
			lines = append(lines, deliveryCheckLine(e, *e.Delivery))
		case e.ModelSwitch != nil:
			lines = append(lines, checkLine{At: e.At.UTC(), Source: e.Source, Sequence: e.Sequence, Build: "unavailable",
				Did:  checkDid{Kind: "model_switch", Operation: string(e.ModelSwitch.State), Reason: e.ModelSwitch.Reason},
				Rule: checkRule{Engine: ruleNotACheck, Evaluations: []checkEvaluation{}}})
		}
	}
	return lines
}

func deliveryCheckLine(e timelineEntry, d report.Delivery) checkLine {
	n := &checkDelivery{Event: d.Event, Outcome: d.Outcome, Attempts: len(d.Attempts)}
	if n.Attempts > 0 {
		n.HTTPStatus = d.Attempts[n.Attempts-1].HTTPStatus
	}
	return checkLine{At: e.At.UTC(), Source: e.Source, Sequence: e.Sequence, Build: "unavailable",
		Did:  checkDid{Kind: "notification"},
		Sent: &checkSent{Action: "none", TurnRetry: "none", LimitWaitReport: "none", Notification: n},
		Rule: checkRule{Engine: ruleNotACheck, Evaluations: []checkEvaluation{}}}
}

func incidentCheckLine(e timelineEntry, r incident.Record, inputs bool) checkLine {
	l := checkLine{At: e.At.UTC(), Source: e.Source, Sequence: e.Sequence, Build: r.Build,
		Did:  checkDid{Kind: r.Kind, DryRun: r.DryRun || r.Outcome == "dry_run", ProbesDropped: r.Probes.Dropped},
		Rule: checkRule{Engine: ruleNotACheck, Evaluations: []checkEvaluation{}}}
	for _, p := range r.Probes.Results {
		l.Did.Probes = append(l.Did.Probes, checkProbe{Route: timelineTarget(p.TargetKey), Tier: p.Tier, OK: p.OK, ErrorClass: p.ErrorClass})
	}
	if r.Kind == "tick" || r.Kind == "control" {
		l.Controls = &checkControls{Before: r.ControlBefore, After: r.ControlAfter}
	}
	if r.Kind == "tick" || r.Kind == "retarget" {
		l.Route = &checkRoute{Before: timelineTarget(r.TargetKey), After: timelineTarget(r.TargetKeyAfter)}
	}
	switch {
	case r.Kind == "tick":
		fillTickLine(&l, r, inputs)
	case r.ControlChange != nil:
		c := r.ControlChange
		l.Did.Operation, l.Did.Caller, l.Did.OwnershipChanged, l.Did.NewEpisode = c.Operation, c.Caller, c.OwnershipChanged, c.NewEpisode
	case r.RouteChange != nil:
		c := r.RouteChange
		l.Did.Operation, l.Did.Caller = c.Operation, c.Caller
		l.Route = &checkRoute{Before: "unavailable", After: timelineTarget(c.TargetKey)}
	case r.Runtime != nil:
		l.Did.Reason, l.Did.Signal = r.Runtime.Reason, r.Runtime.Signal
	}
	return l
}

func fillTickLine(l *checkLine, r incident.Record, inputs bool) {
	o := r.Observation
	l.Saw = &checkSaw{Availability: o.Availability, Adapter: r.Adapter, State: o.State, ErrorClass: o.ErrorClass, Retry: o.Retry,
		Source: o.Source, Category: o.Category, ProviderCode: o.ProviderCode, HTTPStatus: o.HTTPStatus, ExitCode: o.ExitCode,
		Queued: o.Queued, Background: o.Background, AwaitingInput: o.AwaitingInput, Gone: o.Gone,
		LanesActive: o.ActiveChildren, LanesAwaiting: o.AwaitingChildren, LanesErrored: o.ErroredChildren, LanesUnverified: o.ChildrenUnverified}
	gate := timelineGate(r.ControlBefore)
	held := o.Availability == "not_observed" && gate != "enabled" && gate != "unavailable"
	if held {
		l.Saw.Held = gate
	}
	l.Did.Action, l.Did.Outcome, l.Did.Cause = r.Action, r.Outcome, r.Cause
	l.Did.RouteListChanged, l.Did.Refusal, l.Did.ModelFallback = r.RouteListChanged, r.Refusal, r.ModelFallback
	l.Sent = &checkSent{Action: "none", TurnRetry: r.TurnRetry, NewThread: r.NewThread, ContextBytes: r.ContextBytes, Lanes: r.Lanes, LimitWaitReport: r.LimitWaitReport}
	switch r.Action {
	case "wake", "nudge", "reprompt", "handoff", "switch_back":
		if !l.Did.DryRun && r.Cause != incident.StartRefusedCause {
			l.Sent.Action = r.Action
		}
	}
	if ret := r.Returned; ret != nil {
		l.Route.ReturnedFrom, l.Route.ReturnedReason = timelineTarget(ret.FromKey), ret.Reason
	}
	if r.CountersAvailable {
		l.Counters = &checkCounters{Nudges: r.Nudges, Reprompts: r.Reprompts}
	}
	if c := r.Collapsed; c != nil {
		l.Folded = &checkFolded{Count: c.Count, FirstAt: c.FirstAt.UTC(), LastAt: c.LastAt.UTC(), PassedProbes: c.PassedProbes, FailedProbes: c.FailedProbes}
	}
	switch {
	case r.Decisions.Availability != "captured":
		l.Rule.Engine = ruleNotRecorded
	case len(r.Decisions.Evaluations) > 0:
		l.Rule.Engine = ruleEvaluated
	case held:
		l.Rule.Engine = ruleHeldBeforeEngine
	case o.Availability == "unavailable":
		l.Rule.Engine = ruleObservationFailed
	default:
		l.Rule.Engine = ruleEngineNotCalled
	}
	l.Rule.Dropped = r.Decisions.Dropped
	for _, ev := range r.Decisions.Evaluations {
		row := checkEvaluation{Stage: ev.Stage, Action: ev.Action, Cause: ev.Cause}
		if inputs {
			in := ev.Input
			row.Input = &in
		}
		l.Rule.Evaluations = append(l.Rule.Evaluations, row)
	}
}

func (r checkRule) shown() []checkEvaluation {
	n := len(r.Evaluations)
	if n == 0 {
		return nil
	}
	for i, ev := range r.Evaluations {
		if ev.Stage == "handoff_failed" || ev.Stage == "switch_back_failed" {
			if i == 0 {
				break
			}
			return []checkEvaluation{r.Evaluations[i-1], r.Evaluations[n-1]}
		}
	}
	return r.Evaluations[n-1:]
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func appendCount(parts []string, n int, one, many string) []string {
	if n > 0 {
		return append(parts, countOf(n, one, many))
	}
	return parts
}

func appendFlag(parts []string, on bool, text string) []string {
	if on {
		return append(parts, text)
	}
	return parts
}

func (l checkLine) sawText() string {
	s := l.Saw
	if s == nil {
		if c := l.Controls; c != nil {
			return "controls " + controlsText(c)
		}
		return "-"
	}
	switch {
	case s.Held != "":
		return "not observed (" + strings.ReplaceAll(s.Held, "_", " ") + ")"
	case s.Availability == "not_observed":
		return "not observed"
	case s.Availability != "observed":
		return "unavailable"
	}
	parts := []string{s.State}
	failing := s.ErrorClass != "none" && s.ErrorClass != "unavailable"
	switch {
	case failing && s.State == "error":
		parts[0] = "error " + s.ErrorClass
	case failing:
		parts = append(parts, "error "+s.ErrorClass)
	case s.ErrorClass == "unavailable":
		parts = append(parts, "error class unavailable")
	}
	switch s.Retry {
	case "retrying":
		parts = append(parts, "retrying")
	case "not_retrying":
		parts = appendFlag(parts, failing || s.State == "error", "no retry")
	case "unavailable":
		parts = appendFlag(parts, failing || s.State == "error", "retry unavailable")
	default:
		parts = append(parts, "retry "+s.Retry)
	}
	parts = appendCount(parts, s.Queued, "message queued", "messages queued")
	parts = appendCount(parts, s.Background, "background task", "background tasks")
	parts = appendFlag(parts, s.AwaitingInput, "awaiting input")
	parts = appendFlag(parts, s.Gone, "gone")
	parts = appendCount(parts, s.LanesActive, "lane active", "lanes active")
	parts = appendCount(parts, s.LanesAwaiting, "lane waiting on a person", "lanes waiting on a person")
	parts = appendCount(parts, s.LanesErrored, "lane in error", "lanes in error")
	parts = appendFlag(parts, s.LanesUnverified, "lane list incomplete")
	return strings.Join(parts, ", ")
}

func (l checkLine) didText() string {
	d := l.Did
	switch d.Kind {
	case "tick":
		return l.tickDidText()
	case "control", "route_change":
		if d.Operation == "" {
			if d.Kind == "route_change" {
				return "route list change, details unavailable"
			}
			return "control save, details unavailable"
		}
		text := d.Operation
		if d.Kind == "route_change" {
			text = "route list " + text
			if l.Route.After != "unavailable" {
				text += " " + l.Route.After
			}
		}
		text += ", by " + d.Caller
		if d.Caller == "unavailable" {
			text = strings.TrimSuffix(text, ", by unavailable") + ", caller unavailable"
		}
		parts := appendFlag([]string{text}, d.OwnershipChanged, "owner changed")
		return strings.Join(appendFlag(parts, d.NewEpisode, "new error episode"), ", ")
	case "retarget":
		return "retarget " + l.Route.Before + " -> " + l.Route.After
	case "probe":
		return "manual probe: " + probesText(d)
	case "daemon_start", "daemon_stop", "check_refused":
		text := d.Kind + ": " + d.Reason
		if d.Signal != "unavailable" {
			text += " " + d.Signal
		}
		if d.DryRun {
			text += " (dry run)"
		}
		return text
	case "notification":
		return "notification"
	case "model_switch":
		return strings.Join(appendFlag([]string{"model switch " + strings.ReplaceAll(d.Operation, "_", " ")}, d.Reason != "", strings.ReplaceAll(d.Reason, "_", " ")), ", ")
	}
	return "record kind unavailable"
}

func (l checkLine) tickDidText() string {
	d := l.Did
	text := d.Action
	var marks []string
	marks = appendFlag(marks, d.DryRun, "dry run")
	if d.Outcome != "succeeded" && d.Outcome != "dry_run" {
		marks = append(marks, "outcome "+d.Outcome)
		if d.Outcome == "failed" {
			marks[len(marks)-1] = "failed"
		}
	}
	if len(marks) > 0 {
		text += " (" + strings.Join(marks, ", ") + ")"
	}
	r := l.Route
	moved := r.After != "unavailable" && r.Before != r.After
	if moved || d.Action == "handoff" || d.Action == "switch_back" {
		text += " " + r.Before + " -> " + r.After
	}
	parts := []string{text}
	if r.ReturnedFrom != "" {
		parts = append(parts, "returned to primary from "+r.ReturnedFrom+" ("+strings.ReplaceAll(r.ReturnedReason, "_", " ")+")")
	}
	parts = appendFlag(parts, d.RouteListChanged, "standard route list changed")
	parts = appendFlag(parts, d.Refusal == "refused", "refusal counted")
	parts = appendFlag(parts, d.Refusal == "recovered", "refusal recovered")
	parts = appendFlag(parts, d.ModelFallback, "provider used another model")
	return strings.Join(parts, ", ")
}

func (l checkLine) sentText() string {
	s := l.Sent
	if s == nil {
		return "-"
	}
	if n := s.Notification; n != nil {
		text := n.Event + " report: " + n.Outcome + ", " + countOf(n.Attempts, "attempt", "attempts")
		if n.HTTPStatus != 0 {
			text += fmt.Sprintf(", HTTP %d", n.HTTPStatus)
		}
		return text
	}
	var parts []string
	switch s.TurnRetry {
	case "none":
		if s.Action != "none" {
			parts = append(parts, s.Action)
		}
	case "retried", "queued":
		parts = append(parts, "turn retry: "+s.TurnRetry)
	case "nothing_to_retry", "queue_unconfirmed", "unsupported":
		parts = append(parts, "turn retry: "+s.TurnRetry+", then "+s.Action)
	default:
		parts = append(parts, "turn retry: "+s.TurnRetry+", nothing sent")
	}
	if len(parts) > 0 {
		parts = appendFlag(parts, s.NewThread, "in a new thread")
		parts = appendFlag(parts, s.ContextBytes > 0, fmt.Sprintf("%d bytes of context", s.ContextBytes))
	}
	joined := []string{}
	if len(parts) > 0 {
		joined = append(joined, strings.Join(parts, ", "))
	} else if s.Lanes.Retried == 0 && s.LimitWaitReport != "requested" {
		joined = append(joined, "nothing")
	}
	joined = appendCount(joined, s.Lanes.Retried, "lane retried", "lanes retried")
	joined = appendCount(joined, s.Lanes.GivenUp, "lane given up", "lanes given up")
	joined = appendCount(joined, s.Lanes.Deferred, "lane put off", "lanes put off")
	if s.LimitWaitReport != "none" {
		joined = append(joined, "limit_wait report: "+s.LimitWaitReport)
	}
	return strings.Join(joined, "; ")
}

func (l checkLine) ruleText() string {
	switch l.Rule.Engine {
	case ruleNotACheck:
		return "-"
	case ruleHeldBeforeEngine:
		return "held before the engine"
	case ruleObservationFailed:
		return "engine not called: no observation"
	case ruleEngineNotCalled:
		return "engine not called"
	case ruleNotRecorded:
		return "not recorded"
	}
	var pairs []string
	for _, ev := range l.Rule.shown() {
		pairs = append(pairs, ev.Stage+" / "+ev.Cause)
	}
	return strings.Join(pairs, ", then ")
}

func controlsText(c *checkControls) string {
	before, after := timelineGate(c.Before), timelineGate(c.After)
	if before == after {
		return before
	}
	return before + " -> " + after
}

func probesText(d checkDid) string {
	var parts []string
	for _, p := range d.Probes {
		result := "passed"
		if !p.OK {
			result = "failed (" + p.ErrorClass + ")"
		}
		parts = append(parts, p.Route+" "+p.Tier+" "+result)
	}
	return strings.Join(appendCount(parts, d.ProbesDropped, "earlier probe not kept", "earlier probes not kept"), ", ")
}

func checkSpan(d time.Duration) string {
	if d.Abs() < time.Second {
		return d.String()
	}
	out := d.Round(time.Second).String()
	for _, zero := range []string{"m0s", "h0m"} {
		if strings.HasSuffix(out, zero) {
			out = strings.TrimSuffix(out, zero[1:])
		}
	}
	return out
}

func inputText(in incident.DecisionInput) string {
	parts := []string{"state " + in.State}
	parts = appendFlag(parts, in.ErrorClass != "none", "error "+in.ErrorClass)
	if gate := timelineGate(&in.Control); gate != "enabled" {
		parts = append(parts, "controls "+gate)
	}
	if in.Reprompts != 0 || in.MaxReprompts != 0 {
		parts = append(parts, fmt.Sprintf("reprompts %d/%d", in.Reprompts, in.MaxReprompts))
	}
	span := func(name string, d time.Duration) {
		if d != 0 {
			parts = append(parts, name+" "+checkSpan(d))
		}
	}
	span("backoff", in.Backoff)
	span("since last", in.SinceLastReprompt)
	if in.Nudges != 0 || in.MaxNudges != 0 {
		parts = append(parts, fmt.Sprintf("nudges %d/%d", in.Nudges, in.MaxNudges))
	}
	span("unchanged for", in.UnchangedFor)
	span("stall after", in.StallAfter)
	span("since wake", in.SinceWake)
	span("wake interval", in.MinWakeInterval)
	span("reset in", in.ResetIn)
	span("wait if reset within", in.WaitIfResetWithin)
	for _, f := range []struct {
		on   bool
		text string
	}{
		{in.FailoverEligible, "failover eligible"}, {in.FailoverAvailable, "fallback available"}, {in.SwitchBackReady, "switch-back ready"},
		{in.InWindow, "in window"}, {in.NoProgressReached, "no-progress limit reached"}, {in.SendLimitReached, "send limit reached"}, {in.DeadlineReached, "deadline reached"},
		{in.Gone, "gone"}, {in.Retrying, "retrying"}, {in.RetryUnverified, "retry unverified"}, {in.AwaitingInput, "awaiting input"}, {in.ChildrenUnverified, "lane list incomplete"},
	} {
		parts = appendFlag(parts, f.on, f.text)
	}
	parts = appendCount(parts, in.Queued, "message queued", "messages queued")
	parts = appendCount(parts, in.Background, "background task", "background tasks")
	parts = appendCount(parts, in.ActiveChildren, "lane active", "lanes active")
	parts = appendCount(parts, in.AwaitingChildren, "lane waiting on a person", "lanes waiting on a person")
	return strings.Join(parts, ", ")
}

func (l checkLine) detailLines() []string {
	lines := []string{fmt.Sprintf("record: %s #%d, build %s", l.Source, l.Sequence, l.Build)}
	if s := l.Saw; s != nil {
		lines[0] += ", adapter " + s.Adapter + ", check cause " + l.Did.Cause
		if s.Availability == "observed" {
			seen := "seen in: " + s.Source + ", category " + s.Category + ", code " + s.ProviderCode
			if s.HTTPStatus != nil {
				seen += fmt.Sprintf(", HTTP %d", *s.HTTPStatus)
			}
			if s.ExitCode != nil {
				seen += fmt.Sprintf(", exit %d", *s.ExitCode)
			}
			lines = append(lines, seen)
		}
		state := "controls " + controlsText(l.Controls) + "; route " + l.Route.Before
		if l.Counters != nil {
			state += fmt.Sprintf("; after the check: nudges %d, reprompts %d", l.Counters.Nudges, l.Counters.Reprompts)
		}
		lines = append(lines, state)
		if probes := probesText(l.Did); probes != "" {
			lines = append(lines, "probes: "+probes)
		}
	}
	if l.Rule.Dropped > 0 {
		lines = append(lines, countOf(l.Rule.Dropped, "earlier evaluation", "earlier evaluations")+" not kept")
	}
	for _, ev := range l.Rule.Evaluations {
		text := "inputs, " + ev.Stage + " / " + ev.Cause + " -> " + ev.Action + ": "
		if strings.HasPrefix(ev.Stage, "timing_") {
			lines = append(lines, text+"not recorded for timing")
		} else if ev.Input != nil {
			lines = append(lines, text+inputText(*ev.Input))
		}
	}
	return lines
}

func (f checkFolded) text(at time.Time, inputs bool) string {
	clock := func(t time.Time) string {
		if t.Format(time.DateOnly) == at.Format(time.DateOnly) {
			return t.Format("15:04:05Z")
		}
		return t.Format(time.RFC3339)
	}
	text := "+ 1 identical check at " + clock(f.FirstAt)
	if f.Count != 1 {
		text = fmt.Sprintf("+ %d identical checks from %s to %s", f.Count, clock(f.FirstAt), clock(f.LastAt))
	}
	text += ", folded in the record"
	if f.PassedProbes+f.FailedProbes > 0 {
		text += fmt.Sprintf("; their probes: %d passed, %d failed", f.PassedProbes, f.FailedProbes)
	}
	if inputs {
		text += "; their inputs are not kept"
	}
	return text
}

func printCheckLines(w io.Writer, r timelineReport, loop string, inputs bool) {
	switch {
	case loop != "" && r.Device != "":
		fmt.Fprintf(w, "%s on %s\n", loop, r.Device)
	case loop != "":
		fmt.Fprintln(w, loop)
	}
	folded := uint64(0)
	for _, l := range r.CheckLines {
		if l.Folded != nil {
			folded += l.Folded.Count
		}
	}
	since, until := "the oldest record kept", r.ReadAt.Format(time.RFC3339)
	if r.Filter.Since != nil {
		since = r.Filter.Since.Format(time.RFC3339)
	}
	if r.Filter.Until != nil {
		until = r.Filter.Until.Format(time.RFC3339)
	}
	fmt.Fprintf(w, "checks %s to %s; %s", since, until, countOf(len(r.CheckLines), "line", "lines"))
	if folded > 0 {
		fmt.Fprintf(w, ", %s", countOf(int(folded), "folded check", "folded checks"))
	}
	fmt.Fprintf(w, "; %s\n", checkHistoryText(r))
	if len(r.Filter.Kinds) > 0 {
		fmt.Fprintf(w, "only kinds %s\n", strings.Join(r.Filter.Kinds, ","))
	}
	if r.Filter.TargetKey != "" {
		fmt.Fprintf(w, "only route %s\n", timelineTarget(r.Filter.TargetKey))
	}
	if r.Omitted > 0 {
		fmt.Fprintf(w, "%s hidden by --limit\n", countOf(r.Omitted, "older line", "older lines"))
	}
	for _, s := range r.Sources {
		switch {
		case s.Availability == "unavailable":
			fmt.Fprintf(w, "%s could not be read; its lines are missing\n", s.Source)
		case s.Source == report.DeliveryFile && s.Dropped > 0:
			fmt.Fprintf(w, "%s not kept, at times not recorded\n", countOf(int(s.Dropped), "older notification", "older notifications"))
		}
	}
	if r.Control.Availability == "unavailable" {
		fmt.Fprintln(w, "control.json could not be read; this view shows no current controls")
	}
	fmt.Fprintln(w)
	if len(r.CheckLines) == 0 {
		fmt.Fprintln(w, "no lines")
	} else {
		printCheckTable(w, r.CheckLines, inputs)
	}
	fmt.Fprintf(w, "\nnot shown: %s\n", checkLinesNotShown)
}

func checkHistoryText(r timelineReport) string {
	switch r.Sources[0].Availability {
	case "unavailable":
		return "check history unavailable"
	case "not_recorded":
		return "no check history recorded"
	}
	if r.Filter.ReachesPrunedHistory {
		return "this range reaches history that was not kept, so a missing line does not mean nothing happened"
	}
	return "history complete for this range"
}

func printCheckTable(w io.Writer, lines []checkLine, inputs bool) {
	rows := [][5]string{{"time", "saw", "did", "sent", "rule"}}
	for _, l := range lines {
		rows = append(rows, [5]string{l.At.Format(time.RFC3339), l.sawText(), l.didText(), l.sentText(), l.ruleText()})
	}
	var widths [5]int
	for _, row := range rows {
		for i, cell := range row {
			if n := utf8.RuneCountInString(cell); n <= checkColumnMax {
				widths[i] = max(widths[i], n)
			}
		}
	}
	indent := strings.Repeat(" ", widths[0]+2)
	for i, row := range rows {
		text := ""
		for c, cell := range row {
			text += cell
			if c < len(row)-1 {
				text += strings.Repeat(" ", max(0, widths[c]-utf8.RuneCountInString(cell))+2)
			}
		}
		fmt.Fprintln(w, text)
		if i == 0 {
			continue
		}
		l := lines[i-1]
		if inputs {
			for _, detail := range l.detailLines() {
				fmt.Fprintln(w, indent+detail)
			}
		}
		if l.Folded != nil {
			fmt.Fprintln(w, indent+l.Folded.text(l.At, inputs))
		}
	}
}
