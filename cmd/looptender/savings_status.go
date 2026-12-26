package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

const savingsVersion = 1

const savingsDays = 7

const savingsRangeReason = "count_out_of_range"

const savingsRangeText = "Activity counts exceed the supported range."

const savingsBaseline = "compared with a timer that sends at every check"

type savingsStatus struct {
	resetsPartial     bool
	countsHistory     savingsHistory
	Version           int             `json:"version"`
	Period            savingsPeriod   `json:"period"`
	History           savingsHistory  `json:"history"`
	WithheldWakes     savingsCounts   `json:"withheldWakes"`
	SpacedWakes       savingsCounts   `json:"spacedWakes"`
	ChecksSentNothing savingsCounts   `json:"checksSentNothing"`
	Sends             savingsSends    `json:"sends"`
	ContextNow        savingsContext  `json:"contextNow"`
	Resets            savingsResets   `json:"resets"`
	Estimate          savingsEstimate `json:"estimate"`
	Lines             []string        `json:"lines"`
}

func (s savingsStatus) activityHistory() savingsHistory {
	if s.countsHistory.Availability != "" {
		return s.countsHistory
	}
	return s.History
}

func (s savingsStatus) resetHistoryPartial() bool {
	if s.countsHistory.Availability == "" {
		return s.History.Partial
	}
	return s.resetsPartial
}

type savingsPeriod struct {
	From time.Time `json:"from"`
	Days int       `json:"days"`
}

type savingsHistory struct {
	Availability   string   `json:"availability"`
	Reason         string   `json:"reason,omitempty"`
	Partial        bool     `json:"partial"`
	PartialReasons []string `json:"partialReasons"`
}

type savingsCounts struct {
	Availability string          `json:"availability"`
	Reason       string          `json:"reason,omitempty"`
	Total        *int            `json:"total,omitempty"`
	ByReason     []savingsReason `json:"byReason"`
	Text         string          `json:"text"`
}

type savingsReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
	Text   string `json:"text"`
}

type savingsSends struct {
	Availability  string        `json:"availability"`
	Reason        string        `json:"reason,omitempty"`
	Total         *int          `json:"total,omitempty"`
	ByKind        []savingsKind `json:"byKind"`
	Text          string        `json:"text"`
	ContextBlocks *int          `json:"contextBlocks,omitempty"`
	ContextBytes  *int64        `json:"contextBytes,omitempty"`
}

type savingsKind struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type savingsContext struct {
	Availability string     `json:"availability"`
	Reason       string     `json:"reason,omitempty"`
	UsedTokens   *int64     `json:"usedTokens,omitempty"`
	WindowTokens *int64     `json:"windowTokens,omitempty"`
	Estimated    bool       `json:"estimated,omitempty"`
	ReadAt       *time.Time `json:"readAt,omitempty"`
	AgeSeconds   *int64     `json:"ageSeconds,omitempty"`
	Text         string     `json:"text"`
}

type savingsResets struct {
	Availability string         `json:"availability"`
	Reason       string         `json:"reason,omitempty"`
	Partial      bool           `json:"partial"`
	Items        []savingsReset `json:"items"`
	Text         string         `json:"text"`
}

type savingsReset struct {
	At     time.Time             `json:"at"`
	By     string                `json:"by"`
	Before *state.ContextReading `json:"before,omitempty"`
	After  *state.ContextReading `json:"after,omitempty"`
}

type savingsEstimate struct {
	Label          string `json:"label"`
	Availability   string `json:"availability"`
	Reason         string `json:"reason,omitempty"`
	Baseline       string `json:"baseline"`
	WithheldWakes  *int   `json:"withheldWakes,omitempty"`
	LowestReading  *int64 `json:"lowestReading,omitempty"`
	HighestReading *int64 `json:"highestReading,omitempty"`
	LowTokens      *int64 `json:"lowTokens,omitempty"`
	HighTokens     *int64 `json:"highTokens,omitempty"`
	Estimated      bool   `json:"estimated,omitempty"`
	Text           string `json:"text"`
}

var savingsSendKinds = state.ActivitySendKinds

var savingsReasonTexts = map[string]string{
	"idle_unchanged": "the session was idle and no commit or tracked-file change was seen (untracked files are not counted)",
	"network_down":   "the network was down",
	"unavailable":    "no reason was recorded",
	"other":          "a reason outside the fixed vocabulary",
}

func savingsReasonText(cause string) string {
	if s := dockReason(cause); s != "" {
		return s
	}
	if s, ok := savingsReasonTexts[cause]; ok {
		return s
	}
	return "a reason outside the fixed vocabulary"
}

func describeSavings(journal *incident.Journal, spaced savingsSpaced, rollup *state.ActivityRollup, rec *state.ContextRecord, ctx contextStatus, now time.Time) savingsStatus {
	now = now.UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	from := day.AddDate(0, 0, -(savingsDays - 1))
	out := savingsStatus{Version: savingsVersion, Period: savingsPeriod{From: from, Days: savingsDays}}
	out.History = savingsHistory{Availability: "recorded", PartialReasons: []string{}}
	out.SpacedWakes = savingsSpacedOf(spaced, from, now)
	out.ContextNow = savingsContextOf(ctx)

	var withheld, nothing map[string]int
	var sends map[string]int
	var resets []savingsReset
	var blocks int
	var contextBytes int64
	countsHistory := out.History
	if journal == nil {
		out.History.Availability, out.History.Reason = "unavailable", "record_unreadable"
		countsHistory = out.History
	} else {
		withheld, nothing, sends, resets, blocks, contextBytes, countsHistory = savingsTallyWithRollup(*journal, rollup, from, now, &out.History)
		out.resetsPartial = savingsResetHistoryPartial(journal, from, now)
	}
	out.countsHistory = countsHistory
	out.WithheldWakes = savingsCountsOf(withheld, countsHistory, "the session idle and the loop not held; "+savingsBaseline)
	out.ChecksSentNothing = savingsCountsOf(nothing, countsHistory, "holds included")
	out.Sends = savingsSendsOf(sends, countsHistory)
	if journal != nil {
		out.Sends.ContextBlocks, out.Sends.ContextBytes = &blocks, &contextBytes
	}
	out.Resets = savingsResetsOf(resets, rec, out.History, out.resetsPartial)
	out.Estimate = savingsEstimateOf(out.WithheldWakes, countsHistory.Partial, rec, from, now)
	if countsHistory.Reason == savingsRangeReason {
		out.WithheldWakes.Text = savingsRangeText
		out.ChecksSentNothing.Text = savingsRangeText
		out.Sends.Text = savingsRangeText
		out.Estimate.Text = "Estimate unavailable. " + savingsRangeText
	}
	out.Lines = savingsLines(out)
	return out
}

func (s *savingsStatus) markHistoryMissing() {
	const reason, text = "record_missing", "unavailable; incidents.json is missing, though this loop has run checks"
	s.History.Reason, s.countsHistory.Reason = reason, reason
	s.WithheldWakes.Reason, s.WithheldWakes.Text = reason, text
	s.ChecksSentNothing.Reason, s.ChecksSentNothing.Text = reason, text
	s.Sends.Reason, s.Sends.Text = reason, text
	s.Resets.Reason, s.Resets.Text = reason, text
	s.Estimate.Reason, s.Estimate.Text = reason, "estimate unavailable; incidents.json is missing"
	s.Lines = savingsLines(*s)
}

func checksRecorded(st state.File, rollup *state.ActivityRollup) bool {
	return !st.CheckedAt.IsZero() || st.LastCheck != nil || (rollup != nil && !rollup.Since.IsZero())
}

type savingsSpaced struct {
	Availability string
	Days         []savingsSpacedDay
}

type savingsSpacedDay struct {
	Day    string         `json:"day"`
	Counts map[string]int `json:"counts"`
}

const savingsSpacedLimit = 4 << 20

func loadSavingsSpaced(stateDir string) savingsSpaced {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, state.FileName))
	if err != nil {
		return savingsSpaced{Availability: "not_recorded"}
	}
	b, err := io.ReadAll(io.LimitReader(r, savingsSpacedLimit+1))
	r.Close()
	if err != nil || len(b) > savingsSpacedLimit {
		return savingsSpaced{Availability: "record_unreadable"}
	}
	return parseSavingsSpaced(b)
}

func parseSavingsSpaced(b []byte) savingsSpaced {
	var raw struct {
		IdleSpacedDays json.RawMessage `json:"idleSpacedDays"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return savingsSpaced{Availability: "record_unreadable"}
	}
	if len(raw.IdleSpacedDays) == 0 || string(raw.IdleSpacedDays) == "null" {
		return savingsSpaced{Availability: "not_recorded"}
	}
	var days []savingsSpacedDay
	if json.Unmarshal(raw.IdleSpacedDays, &days) != nil {
		return savingsSpaced{Availability: "record_unreadable"}
	}
	for _, d := range days {
		if _, err := time.Parse(time.DateOnly, d.Day); err != nil {
			return savingsSpaced{Availability: "record_unreadable"}
		}
		for _, n := range d.Counts {
			if n < 0 {
				return savingsSpaced{Availability: "record_unreadable"}
			}
		}
	}
	return savingsSpaced{Availability: "recorded", Days: days}
}

func savingsSpacedOf(s savingsSpaced, from, now time.Time) savingsCounts {
	out := savingsCounts{Availability: "unavailable", ByReason: []savingsReason{}}
	switch s.Availability {
	case "recorded":
	case "record_unreadable":
		out.Reason, out.Text = "record_unreadable", "unavailable; the record of spaced wakes in state.json could not be read"
		return out
	default:
		out.Reason, out.Text = "not_recorded", "unavailable; no record of spaced wakes is kept yet"
		return out
	}
	first, last := from.Format(time.DateOnly), now.UTC().Format(time.DateOnly)
	m := map[string]int{}
	for _, d := range s.Days {
		if d.Day < first || d.Day > last {
			continue
		}
		for code, n := range d.Counts {
			m[code] += n
		}
	}
	return savingsCountsOf(m, savingsHistory{Availability: "recorded"}, "checks at which an idle wake was spaced; "+savingsBaseline)
}

func savingsCopyHistory(h savingsHistory) savingsHistory {
	cp := h
	cp.PartialReasons = append([]string{}, h.PartialReasons...)
	return cp
}

func savingsTallyWithRollup(j incident.Journal, rollup *state.ActivityRollup, from, now time.Time, h *savingsHistory) (withheld, nothing, sends map[string]int, resets []savingsReset, blocks int, contextBytes int64, countsHistory savingsHistory) {
	withheld, nothing, sends, resets, fit := savingsTally(j, from, now, h)
	blocks, contextBytes = savingsContextTally(j, from, now)
	countsHistory = savingsCopyHistory(*h)
	if !fit {
		countsHistory.Availability, countsHistory.Reason = "unavailable", savingsRangeReason
		return nil, nil, nil, resets, blocks, contextBytes, countsHistory
	}
	if rollup == nil || rollup.Since.IsZero() || rollup.Since.After(now) || rollup.LastAt.Before(from) || rollup.LastAt.After(now) {
		return withheld, nothing, sends, resets, blocks, contextBytes, countsHistory
	}
	if !containsString(h.PartialReasons, "history_pruned") && !containsString(h.PartialReasons, "collapsed_span") {
		return withheld, nothing, sends, resets, blocks, contextBytes, countsHistory
	}
	hasTrailingGap := savingsJournalHasTickAfter(j, rollup.LastAt, from, now)
	blocks, contextBytes, missing := savingsReconcileDays(j, rollup, from, now, withheld, nothing, sends)
	if !rollup.Since.After(from) && !hasTrailingGap && !missing {
		savingsClearPartialReasons(&countsHistory, "history_pruned", "collapsed_span")
		if j.Pruned.Key.NewestAt != nil && !j.Pruned.Key.NewestAt.Before(from) {
			savingsClearPartialReasons(h, "collapsed_span")
		} else {
			savingsClearPartialReasons(h, "history_pruned", "collapsed_span")
		}
	}
	return withheld, nothing, sends, resets, blocks, contextBytes, countsHistory
}

type savingsRecordedRange struct {
	first, last time.Time
	count       int
	class       state.ActivityClass
}

func savingsReconcileDays(j incident.Journal, rollup *state.ActivityRollup, from, now time.Time, withheld, nothing, sends map[string]int) (blocks int, contextBytes int64, missing bool) {
	first := from.UTC().Format(time.DateOnly)
	last := rollup.LastAt.UTC().Format(time.DateOnly)
	var days []state.ActivityRollupDay
	for _, d := range rollup.Days {
		if d.Day < first || d.Day > last {
			continue
		}
		d.WithheldWakes = maps.Clone(d.WithheldWakes)
		d.ChecksSentNothing = maps.Clone(d.ChecksSentNothing)
		d.Sends = maps.Clone(d.Sends)
		for kind, count := range d.Sends {
			if count > 0 && !containsString(savingsSendKinds, kind) {
				missing = true
				delete(d.Sends, kind)
			}
		}
		for reason, count := range d.WithheldWakes {
			if count > d.ChecksSentNothing[reason] {
				missing = true
				delete(d.WithheldWakes, reason)
				delete(d.ChecksSentNothing, reason)
				continue
			}
			if count > 0 {
				d.ChecksSentNothing[reason] -= count
			}
		}
		days = append(days, d)
		blocks += d.ContextBlocks
		contextBytes += d.ContextBytes
	}
	var ranges []savingsRecordedRange
	add := func(first, last time.Time, count int, cls state.ActivityClass) {
		if count > 0 && !last.Before(rollup.Since) && !first.After(rollup.LastAt) {
			ranges = append(ranges, savingsRecordedRange{first, last, count, cls})
		}
	}
	for _, r := range j.Records {
		if r.Kind != "tick" || r.DryRun || r.Outcome == "dry_run" {
			continue
		}
		cls := savingsClassifyTick(r)
		at := r.CheckStartedAt
		if !at.Before(from) && !at.After(now) {
			add(at, at, 1, cls)
			if cls.ContextBytes > 0 && (at.Before(rollup.Since) || at.After(rollup.LastAt)) {
				blocks++
				contextBytes += int64(cls.ContextBytes)
			}
		}
		c, _ := savingsFoldedChecks(r.Collapsed, from, now)
		if c.Count == 0 || (cls.NothingReason == "" && cls.SendKind == "") {
			continue
		}
		n := int(c.Count)
		if n >= 2 && c.FirstAt.Before(c.LastAt) {
			add(c.FirstAt, c.FirstAt, 1, cls)
			add(c.LastAt, c.LastAt, 1, cls)
			n -= 2
		}
		add(c.FirstAt, c.LastAt, n, cls)
	}
	sort.Slice(ranges, func(i, k int) bool { return ranges[i].last.Before(ranges[k].last) })
	for _, r := range ranges {
		if !r.match(days) {
			missing = true
		}
	}
	if !savingsCombinedCountsFit(nothing, sends, days) {
		blocks, contextBytes = savingsContextTally(j, from, now)
		return blocks, contextBytes, true
	}
	for _, d := range days {
		savingsMergeCounts(withheld, d.WithheldWakes)
		savingsMergeCounts(nothing, d.WithheldWakes)
		savingsMergeCounts(nothing, d.ChecksSentNothing)
		savingsMergeCounts(sends, d.Sends)
	}
	return blocks, contextBytes, missing
}

func savingsCombinedCountsFit(nothing, sends map[string]int, days []state.ActivityRollupDay) bool {
	remainingSilent, remainingSent := math.MaxInt, math.MaxInt
	fits := func(remaining *int, counts map[string]int) bool {
		for _, n := range counts {
			if n < 0 || n > *remaining {
				return false
			}
			*remaining -= n
		}
		return true
	}
	if !fits(&remainingSilent, nothing) || !fits(&remainingSent, sends) {
		return false
	}
	for _, d := range days {
		if !fits(&remainingSilent, d.WithheldWakes) || !fits(&remainingSilent, d.ChecksSentNothing) || !fits(&remainingSent, d.Sends) {
			return false
		}
	}
	return true
}

func (r savingsRecordedRange) match(days []state.ActivityRollupDay) bool {
	start, end := r.first.UTC().Format(time.DateOnly), r.last.UTC().Format(time.DateOnly)
	remaining := r.count
	for _, d := range days {
		if d.Day < start || d.Day > end {
			continue
		}
		key, pool := r.class.NothingReason, d.ChecksSentNothing
		if r.class.WithheldWake {
			pool = d.WithheldWakes
		} else if r.class.SendKind != "" {
			key, pool = r.class.SendKind, d.Sends
		}
		if matched := min(pool[key], remaining); matched > 0 {
			pool[key] -= matched
			remaining -= matched
		}
		if remaining == 0 {
			return true
		}
	}
	return r.class.NothingReason == "" && r.class.SendKind == ""
}

func savingsMergeCounts(dst, src map[string]int) {
	for k, n := range src {
		dst[k] += n
	}
}

func savingsJournalHasTickAfter(j incident.Journal, cutoff, from, now time.Time) bool {
	for _, r := range j.Records {
		if r.Kind != "tick" || r.DryRun || r.Outcome == "dry_run" {
			continue
		}
		if c := r.Collapsed; c != nil && c.Count > 0 && c.LastAt.After(cutoff) && !c.FirstAt.After(now) {
			return true
		}
		if r.CheckStartedAt.Before(from) || r.CheckStartedAt.After(now) {
			continue
		}
		if r.CheckStartedAt.After(cutoff) {
			return true
		}
	}
	return false
}

func savingsFoldedChecks(c *incident.Collapsed, from, through time.Time) (incident.Collapsed, bool) {
	if c == nil || c.Count == 0 || c.FirstAt.After(through) || c.LastAt.Before(from) {
		return incident.Collapsed{}, false
	}
	if !c.FirstAt.Before(from) && !c.LastAt.After(through) {
		return *c, false
	}
	if c.Count >= 2 {
		for _, at := range []time.Time{c.FirstAt, c.LastAt} {
			if !at.Before(from) && !at.After(through) {
				return incident.Collapsed{Count: 1, FirstAt: at, LastAt: at}, true
			}
		}
	}
	return incident.Collapsed{}, true
}

func savingsClearPartialReasons(h *savingsHistory, drop ...string) {
	kept := make([]string, 0, len(h.PartialReasons))
	for _, reason := range h.PartialReasons {
		if !containsString(drop, reason) {
			kept = append(kept, reason)
		}
	}
	h.PartialReasons = kept
	h.Partial = len(kept) > 0
}

func savingsClassifyTick(r incident.Record) state.ActivityClass {
	return state.ClassifyActivityCheck(state.ActivityCheck{
		At:             r.CheckStartedAt,
		Action:         r.Action,
		Cause:          r.Cause,
		Outcome:        r.Outcome,
		TurnRetry:      r.TurnRetry,
		DryRun:         r.DryRun,
		ControlEnabled: timelineGate(r.ControlBefore) == "enabled",
		ObservedIdle:   savingsObservedIdle(r.Observation),
		ContextBytes:   r.ContextBytes,
	})
}

func savingsTally(j incident.Journal, from, now time.Time, h *savingsHistory) (withheld, nothing, sends map[string]int, resets []savingsReset, fit bool) {
	remainingSilent, remainingSent := math.MaxInt, math.MaxInt
	fit = true
	withheld, nothing, sends = map[string]int{}, map[string]int{}, map[string]int{}
	inPeriod := func(t time.Time) bool { return !t.Before(from) && !t.After(now) }
	var tiered uint64
	for _, t := range []incident.TierPruned{j.Pruned.Key, j.Pruned.Condition, j.Pruned.Activity, j.Pruned.Routine} {
		tiered += t.Count
		if t.NewestAt != nil && !t.NewestAt.Before(from) {
			savingsPartial(h, "history_pruned")
		}
	}
	if j.Dropped > tiered {
		savingsPartial(h, "history_dropped")
	}
	for _, r := range j.Records {
		if r.Kind == "control" && r.ControlChange != nil {
			c := r.ControlChange
			if (c.Operation == sessionResetByThread || c.Operation == sessionResetByTerminal) && inPeriod(c.SaveObservedAt) {
				by := "terminal"
				if c.Operation == sessionResetByThread {
					by = "thread"
				}
				resets = append(resets, savingsReset{At: c.SaveObservedAt, By: by})
			}
			continue
		}
		if r.Kind != "tick" || r.DryRun || r.Outcome == "dry_run" {
			continue
		}
		cls := savingsClassifyTick(r)
		c, partial := savingsFoldedChecks(r.Collapsed, from, now)
		if partial {
			savingsPartial(h, "collapsed_span")
		}
		remaining := remainingSilent
		if cls.SendKind != "" {
			remaining = remainingSent
		} else if cls.NothingReason == "" {
			continue
		}
		current := 0
		if inPeriod(r.CheckStartedAt) {
			current = 1
		}
		if current > remaining || c.Count > uint64(remaining-current) {
			fit = false
			continue
		}
		n := int(c.Count) + current
		if n == 0 {
			continue
		}
		if cls.NothingReason != "" {
			remainingSilent -= n
			nothing[cls.NothingReason] += n
			if cls.WithheldWake {
				withheld[cls.NothingReason] += n
			}
		} else if cls.SendKind != "" {
			remainingSent -= n
			sends[cls.SendKind] += n
		}
	}
	sort.SliceStable(resets, func(a, b int) bool { return resets[a].At.Before(resets[b].At) })
	return withheld, nothing, sends, resets, fit
}

func savingsContextTally(j incident.Journal, from, now time.Time) (checks int, bytes int64) {
	for _, r := range j.Records {
		if r.Kind != "tick" || r.DryRun || r.ContextBytes <= 0 || r.CheckStartedAt.Before(from) || r.CheckStartedAt.After(now) {
			continue
		}
		checks++
		bytes += int64(r.ContextBytes)
	}
	return checks, bytes
}

func savingsObservedIdle(o incident.Observation) bool {
	return o.Availability == "observed" && o.State == "idle"
}

func savingsPartial(h *savingsHistory, reason string) {
	h.Partial = true
	if !containsString(h.PartialReasons, reason) {
		h.PartialReasons = append(h.PartialReasons, reason)
	}
}

func savingsCountsOf(m map[string]int, h savingsHistory, qualifier string) savingsCounts {
	out := savingsCounts{Availability: h.Availability, Reason: h.Reason, ByReason: []savingsReason{}}
	if h.Availability != "recorded" {
		out.Text = "unavailable; incidents.json could not be read"
		return out
	}
	total := 0
	for cause, n := range m {
		total += n
		out.ByReason = append(out.ByReason, savingsReason{Reason: cause, Count: n, Text: savingsReasonText(cause)})
	}
	sort.Slice(out.ByReason, func(a, b int) bool {
		x, y := out.ByReason[a], out.ByReason[b]
		return x.Count > y.Count || x.Count == y.Count && x.Reason < y.Reason
	})
	out.Total = &total
	parts := make([]string, 0, len(out.ByReason))
	for _, r := range out.ByReason {
		parts = append(parts, fmt.Sprintf("%d %s", r.Count, r.Reason))
	}
	out.Text = savingsAtLeast(h) + dockPlural(total, "check", "checks") + " (" + qualifier + ")"
	if len(parts) > 0 {
		out.Text += ": " + strings.Join(parts, ", ")
	}
	return out
}

func savingsAtLeast(h savingsHistory) string {
	if h.Partial {
		return "at least "
	}
	return ""
}

func savingsSendsOf(m map[string]int, h savingsHistory) savingsSends {
	out := savingsSends{Availability: h.Availability, Reason: h.Reason, ByKind: []savingsKind{}}
	if h.Availability != "recorded" {
		out.Text = "unavailable; incidents.json could not be read"
		return out
	}
	total := 0
	var parts []string
	for _, k := range savingsSendKinds {
		if n := m[k]; n > 0 {
			total += n
			out.ByKind = append(out.ByKind, savingsKind{Kind: k, Count: n})
			parts = append(parts, fmt.Sprintf("%d %s", n, k))
		}
	}
	out.Total = &total
	out.Text = savingsAtLeast(h) + dockPlural(total, "send", "sends")
	if len(parts) > 0 {
		out.Text += ": " + strings.Join(parts, ", ")
	}
	return out
}

func savingsContextOf(c contextStatus) savingsContext {
	out := savingsContext{Availability: c.Availability, Reason: c.Reason, Text: c.Text}
	if c.Availability == "recorded" {
		out.UsedTokens, out.WindowTokens, out.Estimated, out.ReadAt, out.AgeSeconds = c.UsedTokens, c.WindowTokens, c.Estimated, c.ReadAt, c.AgeSeconds
		out.Text = c.Text + ", read " + c.Age
	}
	return out
}

func savingsResetHistoryPartial(j *incident.Journal, from, now time.Time) bool {
	if j.SchemaVersion < 4 || j.Dropped > j.Pruned.Total() || j.Pruned.Key.Count != 0 || j.Pruned.Key.NewestAt != nil {
		return true
	}
	for i := range j.Records {
		r := &j.Records[i]
		if r.Kind != "control" || r.ControlChange == nil {
			continue
		}
		c := r.ControlChange
		if c.Operation == "unavailable" && !c.SaveObservedAt.Before(from) && !c.SaveObservedAt.After(now) {
			return true
		}
	}
	return false
}

func savingsResetsOf(resets []savingsReset, rec *state.ContextRecord, h savingsHistory, partial bool) savingsResets {
	out := savingsResets{Availability: h.Availability, Reason: h.Reason, Items: []savingsReset{}}
	if h.Availability != "recorded" {
		out.Text = "unavailable; incidents.json could not be read"
		return out
	}
	out.Partial = partial
	for _, r := range resets {
		if rec != nil {
			for i := range rec.Recent {
				x := rec.Recent[i]
				if x.At.Before(r.At) {
					r.Before = &x
				} else if r.After == nil {
					r.After = &x
				}
			}
		}
		out.Items = append(out.Items, r)
	}
	if len(out.Items) == 0 {
		out.Text = "none in the period"
		if partial {
			out.Text = "none in the available history; some reset records may be missing"
		}
		return out
	}
	parts := make([]string, 0, len(out.Items))
	for _, r := range out.Items {
		parts = append(parts, fmt.Sprintf("%s by %s, before %s, after %s", when(r.At), r.By, savingsReading(r.Before), savingsReading(r.After)))
	}
	out.Text = strings.Join(parts, "; ")
	if partial {
		out.Text = "at least " + dockPlural(len(out.Items), "reset", "resets") + ": " + out.Text
	}
	return out
}

func savingsReading(r *state.ContextReading) string {
	if r == nil {
		return "not recorded"
	}
	return groupDigits(r.UsedTokens) + " tokens"
}

func savingsEstimateOf(w savingsCounts, _ bool, rec *state.ContextRecord, from, now time.Time) savingsEstimate {
	out := savingsEstimate{Label: "estimate", Availability: "unavailable", Baseline: savingsBaseline}
	if w.Total == nil {
		out.Reason, out.Text = w.Reason, "estimate unavailable; incidents.json could not be read"
		return out
	}
	first, last := from.Format(time.DateOnly), now.UTC().Format(time.DateOnly)
	var low, high int64
	found := false
	if rec != nil {
		for _, d := range rec.Days {
			if d.Day < first || d.Day > last || d.Count <= 0 {
				continue
			}
			if !found || d.Lowest < low {
				low = d.Lowest
			}
			if !found || d.Highest > high {
				high = d.Highest
			}
			found = true
			out.Estimated = out.Estimated || d.Estimated
		}
	}
	if !found {
		out.Estimated = false
		out.Reason, out.Text = "no_readings", "estimate unavailable; no context window reading was recorded in the period"
		return out
	}
	n := *w.Total
	out.WithheldWakes, out.LowestReading, out.HighestReading = &n, &low, &high
	out.Reason = "consumption_not_measured"
	out.Text = "token savings unavailable; context size and withheld checks do not measure token consumption or subscription allowance; cache reuse and provider accounting are unknown"
	return out
}

func savingsLines(s savingsStatus) []string {
	period := fmt.Sprintf("last %d UTC days", s.Period.Days)
	lines := []string{
		fmt.Sprintf("counts:    %s, from looptender's records; not measured savings; diagnostic only, no decision uses it", period),
		"  withheld wakes: " + s.WithheldWakes.Text,
		"  spaced wakes: " + s.SpacedWakes.Text,
		"  checks that sent nothing: " + s.ChecksSentNothing.Text,
		"  sends: " + s.Sends.Text,
		"  context window now: " + s.ContextNow.Text,
		"  session resets: " + s.Resets.Text,
		"  " + s.Estimate.Text,
	}
	if s.History.Partial {
		lines = append(lines, "  history: incomplete for the period ("+strings.Join(s.History.PartialReasons, ", ")+"); counts are at least those shown")
	}
	return lines
}

func printSavings(w io.Writer, s savingsStatus) {
	for _, l := range s.Lines {
		fmt.Fprintln(w, l)
	}
}
