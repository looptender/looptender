package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/state"
)

const dockUsagePath = "api/v1/usage"

const dockMaxUsageResponse = 2 << 20

const (
	dockUsageMaxReasons = 6
	dockUsageMaxResets  = 8
)

type dockUsagePage struct {
	SchemaVersion int             `json:"schemaVersion"`
	ReadOnly      bool            `json:"readOnly"`
	ReadAt        time.Time       `json:"readAt"`
	Complete      bool            `json:"complete"`
	Lede          string          `json:"lede"`
	Period        string          `json:"period"`
	Total         []string        `json:"total"`
	Mechanism     string          `json:"mechanism"`
	Context       []string        `json:"context"`
	Chat          string          `json:"chat"`
	Loops         []dockUsageLoop `json:"loops"`
}

type dockUsageLoop struct {
	Measurement usageMeasurement `json:"measurement"`
	Key         string           `json:"key"`
	Name        string           `json:"name"`
	Brief       []string         `json:"brief"`
	Did         []string         `json:"did"`
	Window      []string         `json:"window"`
	Days        []dockUsageDay   `json:"days"`
}

type dockUsageDay struct {
	Day       string `json:"day"`
	Lowest    string `json:"lowest"`
	Highest   string `json:"highest"`
	Last      string `json:"last"`
	Window    string `json:"window"`
	Estimated bool   `json:"estimated,omitempty"`
}

const (
	dockUsageLede      = "This page is about what looptender did for your loops: the checks where it sent nothing, the messages it sent, and what is recorded about each conversation's context window. Allowance readings for each route are on the Routes page."
	dockUsageMechanism = "Withheld checks count occasions when looptender sent nothing to an idle session, compared with a timer that sends at every check. They do not establish how many turns or tokens a different timer would have used."
	dockUsageChat      = "In an ordinary chat nobody is woken at all, so there looptender adds messages rather than withholding them."
)

var dockUsageContext = []string{
	"Withholding a wake starts no turn at that check. Whether the conversation then grows more slowly is not measured.",
	"With prompt_goal_on_change set, a goal that has not changed is sent as one line instead of in full.",
	"A session reset is something a person runs, from the thread or a terminal.",
	"The automatic reset at a threshold (context_window.reset_at) is a preview only: this build never resets or compacts a conversation by itself.",
}

type dockUsageInput struct {
	Key, Name string
	Status    *statusOut
}

func buildDockUsagePage(loops []dockUsageInput, now time.Time, complete bool) dockUsagePage {
	p := dockUsagePage{SchemaVersion: dockSchemaVersion, ReadOnly: true, ReadAt: now, Complete: complete, Lede: dockUsageLede,
		Mechanism: dockUsageMechanism, Context: dockUsageContext, Chat: dockUsageChat, Total: []string{}, Loops: []dockUsageLoop{}}
	p.Period = dockUsagePeriod(loops, now)
	for _, in := range loops {
		p.Loops = append(p.Loops, dockUsageLoopOf(in))
	}
	p.Total = dockUsageTotals(loops)
	return p
}

func dockUsagePeriod(loops []dockUsageInput, now time.Time) string {
	for _, in := range loops {
		if in.Status != nil && in.Status.Savings.Version != 0 {
			s := in.Status.Savings
			return fmt.Sprintf("This week means the last %d UTC days, from %s, today included. Wake and message counts come from looptender's records; context readings describe occupancy. Check/context records alone do not measure consumption or subscription savings; any supplied usage export has its own period below.",
				s.Period.Days, s.Period.From.UTC().Format("Mon 2 Jan"))
		}
	}
	return "This week means the last 7 UTC days, today included. Wake and message counts come from looptender's records; context readings describe occupancy. Check/context records alone do not measure consumption or subscription savings; any supplied usage export has its own period below."
}

func dockUsageReadable(st *statusOut) bool {
	return st != nil && !st.journalMissing && st.Savings.Version != 0 && st.Savings.History.Availability == "recorded" && st.Savings.WithheldWakes.Total != nil
}

type dockUsageSum struct {
	n           int
	unavailable bool
}

func (s *dockUsageSum) add(n int) {
	if n < 0 || n > math.MaxInt-s.n {
		s.unavailable = true
		return
	}
	s.n += n
}

func dockUsagePicker(loops []dockUsageInput) string {
	var withheld dockUsageSum
	any, partial := false, false
	for _, in := range loops {
		if !dockUsageReadable(in.Status) {
			if in.Status != nil && in.Status.Savings.activityHistory().Reason == savingsRangeReason {
				return "Withheld wake count unavailable"
			}
			continue
		}
		any = true
		withheld.add(*in.Status.Savings.WithheldWakes.Total)
		partial = partial || in.Status.Savings.activityHistory().Partial
	}
	switch {
	case !any:
		return "Nothing recorded"
	case withheld.unavailable:
		return "Withheld wake count unavailable"
	case withheld.n == 0 && partial:
		return "No withheld wakes in the available history this week"
	case withheld.n == 0:
		return "Nothing withheld this week"
	}
	return dockUsageAtLeast(partial, true) + dockUsageCount(withheld.n, "wake", "wakes") + " withheld this week"
}

func dockUsageTotals(loops []dockUsageInput) []string {
	if len(loops) == 0 {
		return []string{"No loops are registered, so there is nothing to count."}
	}
	var nothing, withheld, sends, resets dockUsageSum
	var counted, unread, outOfRange int
	partial, partialResets := false, false
	for _, in := range loops {
		if !dockUsageReadable(in.Status) {
			if in.Status != nil && in.Status.Savings.activityHistory().Reason == savingsRangeReason {
				outOfRange++
			} else {
				unread++
			}
			continue
		}
		s := in.Status.Savings
		counted++
		partial = partial || s.activityHistory().Partial
		partialResets = partialResets || s.resetHistoryPartial()
		withheld.add(*s.WithheldWakes.Total)
		if s.ChecksSentNothing.Total != nil {
			nothing.add(*s.ChecksSentNothing.Total)
		}
		if s.Sends.Total != nil {
			sends.add(*s.Sends.Total)
		}
		resets.add(len(s.Resets.Items))
	}
	out := []string{}
	if counted == 0 && outOfRange == 0 {
		return append(out, "No loop's check history could be read, so nothing can be counted this week.")
	}
	count := func(sum dockUsageSum, one, many, action, zero, label string, incomplete bool) string {
		if sum.unavailable {
			return label + " count unavailable"
		}
		n := sum.n
		if incomplete && n == 0 {
			return zero
		}
		return dockUsageAtLeast(incomplete, false) + dockUsageCount(n, one, many) + action
	}
	if counted > 0 {
		out = append(out, fmt.Sprintf("Across %s this week: %s, %s, %s and %s.",
			dockUsageCount(counted, "loop", "loops"),
			count(nothing, "check", "checks", " sent nothing", "0 silent checks recorded", "silent check", partial),
			count(withheld, "wake", "wakes", " withheld", "0 withheld wakes recorded", "withheld wake", partial),
			count(sends, "message", "messages", " sent", "0 messages of a recognized type", "message", partial),
			count(resets, "session reset", "session resets", "", "0 session resets recorded", "session reset", partialResets)))
	}
	if outOfRange > 0 {
		out = append(out, savingsRangeText+" Excluded "+dockUsageCount(outOfRange, "loop", "loops")+" from weekly totals.")
	}
	if unread > 0 {
		out = append(out, fmt.Sprintf("%s could not be read and %s not counted.", dockUsageCountOf(unread, "loop's history", "loops' histories"), dockUsageIsAre(unread)))
	}
	if partial && !partialResets {
		out = append(out, "Some check history is missing. The activity counts may be higher.")
	} else if partial {
		out = append(out, "Some of this week's history is missing for at least one loop, so these totals are at least the figures shown.")
	} else if partialResets {
		out = append(out, "Some session reset records may be missing.")
	}
	return out
}

func dockUsageIsAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func dockUsageLoopOf(in dockUsageInput) dockUsageLoop {
	out := dockUsageLoop{Key: in.Key, Name: in.Name, Brief: []string{}, Did: []string{}, Window: []string{}, Days: []dockUsageDay{}}
	st := in.Status
	out.Measurement = unavailableUsage("Usage trend unavailable; no bounded local evidence export.")
	if st != nil && st.UsageMeasurement.Availability != "" {
		out.Measurement = st.UsageMeasurement
	}
	if st == nil || st.Savings.Version == 0 {
		line := "Nothing is recorded for this loop that this page can read, so there is nothing to count."
		out.Brief, out.Did = []string{line}, []string{line}
		return out
	}
	s := st.Savings
	if !dockUsageReadable(st) {
		line := "This loop's check history could not be read, so what looptender did this week cannot be counted."
		if s.activityHistory().Reason == savingsRangeReason {
			line = savingsRangeText
		} else if st.journalMissing {
			line = "No check history is recorded for this loop. Weekly activity counts are unavailable."
		}
		out.Brief, out.Did = []string{line}, []string{line}
		if st.journalMissing || s.SpacedWakes.Total != nil {
			out.Did = append(out.Did, dockUsageSpaced(s.SpacedWakes), dockUsageEstimate(s))
		}
	} else {
		withheld := dockUsageWithheld(s)
		sends := dockUsageSends(s)
		estimate := dockUsageEstimate(s)
		out.Did = append(out.Did, dockUsageNothing(s), withheld, sends)
		if c := dockUsageContextSent(s); c != "" {
			out.Did = append(out.Did, c)
		}
		out.Did = append(out.Did, dockUsageSpaced(s.SpacedWakes), estimate)
		if h := dockUsageHistory(s.activityHistory()); h != "" {
			out.Did = append(out.Did, h)
		}
		out.Brief = []string{withheld, sends, estimate}
	}
	out.Window, out.Days = dockUsageContextOf(st)
	if len(out.Window) > 0 {
		out.Brief = append(out.Brief, out.Window[0])
	}
	return out
}

func dockUsageNothing(s savingsStatus) string {
	c := s.ChecksSentNothing
	if c.Total == nil {
		return "Checks that sent nothing: unavailable."
	}
	least := dockUsageAtLeast(s.activityHistory().Partial, true)
	if *c.Total == 0 {
		if least != "" {
			return "0 checks sent nothing in the history that remains for this week."
		}
		return "0 checks sent nothing this week."
	}
	return least + dockUsageCount(*c.Total, "check", "checks") + " sent nothing" + dockUsageBreakdown(c.ByReason, *c.Total) + "."
}

func dockUsageWithheld(s savingsStatus) string {
	w := s.WithheldWakes
	if *w.Total == 0 {
		if s.activityHistory().Partial {
			return "No wakes were withheld in the history that remains for this week."
		}
		return "No wakes were withheld this week."
	}
	return dockUsageAtLeast(s.activityHistory().Partial, true) + dockUsageCount(*w.Total, "wake", "wakes") + " withheld" + dockUsageBreakdown(w.ByReason, *w.Total) + "."
}

func dockUsageBreakdown(rs []savingsReason, total int) string {
	type part struct {
		text string
		n    int
	}
	var parts []part
	at := map[string]int{}
	for _, r := range rs {
		if r.Count <= 0 {
			continue
		}
		text := r.Text
		if text == "" {
			text = savingsReasonText(r.Reason)
		}
		if i, ok := at[text]; ok {
			parts[i].n += r.Count
			continue
		}
		at[text] = len(parts)
		parts = append(parts, part{text, r.Count})
	}
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 1 && parts[0].n == total {
		return ", all because " + parts[0].text
	}
	words := []string{}
	rest := 0
	for i, p := range parts {
		if i >= dockUsageMaxReasons {
			rest += p.n
			continue
		}
		words = append(words, groupDigits(int64(p.n))+" because "+p.text)
	}
	if rest > 0 {
		words = append(words, groupDigits(int64(rest))+" for other reasons")
	}
	return ": " + strings.Join(words, ", ")
}

var dockUsageKinds = map[string][2]string{
	"wake":        {"wake", "wakes"},
	"nudge":       {"nudge", "nudges"},
	"reprompt":    {"re-prompt", "re-prompts"},
	"turn_retry":  {"retry", "retries"},
	"handoff":     {"handoff to another route", "handoffs to another route"},
	"switch_back": {"switch back to the first route", "switches back to the first route"},
}

func dockUsageSends(s savingsStatus) string {
	m := s.Sends
	if m.Total == nil {
		return "Messages sent: unavailable."
	}
	if *m.Total == 0 {
		if s.activityHistory().Partial {
			return "This week's available history shows no messages of a recognized type."
		}
		return "No messages were sent this week, so looptender added no turns."
	}
	words := []string{}
	for _, k := range m.ByKind {
		if k.Count <= 0 {
			continue
		}
		w, ok := dockUsageKinds[k.Kind]
		if !ok {
			w = [2]string{"other message", "other messages"}
		}
		words = append(words, dockUsageCount(k.Count, w[0], w[1]))
	}
	added := "Each is a turn looptender added to the conversation."
	if *m.Total == 1 {
		added = "It is a turn looptender added to the conversation."
	}
	text := dockUsageAtLeast(s.activityHistory().Partial, true) + dockUsageCount(*m.Total, "message", "messages") + " sent"
	if len(words) > 0 {
		text += ": " + strings.Join(words, ", ")
	}
	return text + ". " + added
}

func dockUsageContextSent(s savingsStatus) string {
	m := s.Sends
	if m.ContextBlocks == nil || m.ContextBytes == nil || *m.ContextBlocks == 0 {
		return ""
	}
	return fmt.Sprintf("%s carried the supervision context, %s bytes in all.",
		dockUsageCountOf(*m.ContextBlocks, "check's messages", "checks' messages"), groupDigits(*m.ContextBytes))
}

func dockUsageSpaced(c savingsCounts) string {
	if c.Availability != "recorded" || c.Total == nil {
		if c.Reason == "record_unreadable" {
			return "Spaced wakes: unavailable; the record of spaced wakes could not be read."
		}
		return "Spaced wakes: unavailable; this loop's records hold no count of spaced wakes."
	}
	if *c.Total == 0 {
		return "No wakes were spaced this week."
	}
	return dockUsageCount(*c.Total, "wake", "wakes") + " spaced: at " + dockUsageThese(*c.Total) +
		" the session was idle and no commit or tracked-file change was seen (untracked files are not counted), so looptender spaced its wakes out where a plain timer would have sent. They are not added to the withheld wakes or the estimate."
}

func dockUsageThese(n int) string {
	if n == 1 {
		return "that check"
	}
	return "each of those checks"
}

func dockUsageEstimate(_ savingsStatus) string {
	return "Token savings unavailable: context size and withheld checks do not measure token consumption or subscription allowance. Cache reuse and provider accounting are unknown."
}

func dockUsageHistory(h savingsHistory) string {
	if !h.Partial {
		return ""
	}
	why := []string{}
	for _, r := range h.PartialReasons {
		switch r {
		case "history_pruned":
			why = append(why, "older records were pruned")
		case "history_dropped":
			why = append(why, "an older build removed records")
		case "collapsed_span":
			why = append(why, "a run of repeated checks crossed the period boundary")
		}
	}
	text := "Some of this week's history is missing"
	if len(why) > 0 {
		text += " (" + strings.Join(why, "; ") + ")"
	}
	return text + ", so these counts are at least the figures shown."
}

func dockUsageContextOf(st *statusOut) ([]string, []dockUsageDay) {
	s, c := st.Savings, st.ContextWindow
	out, days := []string{}, []dockUsageDay{}
	switch {
	case c.Reason == "not_supported" || s.ContextNow.Reason == "not_supported":
		out = append(out, "This loop's agent reports no context window size, so there is no context reading for it.")
	case c.Availability != "recorded" || s.ContextNow.Availability != "recorded":
		out = append(out, "No context window reading has been recorded for this thread yet.")
	default:
		out = append(out, "The latest context reading: "+s.ContextNow.Text+".")
		if e := s.Estimate; e.LowestReading != nil && e.HighestReading != nil {
			if *e.LowestReading == *e.HighestReading {
				out = append(out, "This week's readings were all "+groupDigits(*e.LowestReading)+" tokens.")
			} else {
				out = append(out, "This week's lowest reading was "+groupDigits(*e.LowestReading)+" tokens and the highest "+groupDigits(*e.HighestReading)+" tokens.")
			}
		} else if e.Reason == "no_readings" {
			out = append(out, "No reading was recorded this week.")
		}
		first := s.Period.From.UTC().Format(time.DateOnly)
		last := s.Period.From.UTC().AddDate(0, 0, s.Period.Days-1).Format(time.DateOnly)
		for _, d := range c.Days {
			if d.Day < first || d.Day > last || d.Count <= 0 {
				continue
			}
			days = append(days, dockUsageDayOf(d))
		}
		if n := len(c.Recent); n > 0 {
			vals := make([]string, 0, n)
			for _, r := range c.Recent {
				vals = append(vals, groupDigits(r.UsedTokens))
			}
			out = append(out, fmt.Sprintf("The last %s, oldest first: %s tokens.", dockUsageCountOf(n, "reading", "readings"), strings.Join(vals, ", ")))
		}
	}
	if r := dockUsageResets(s); !st.journalMissing && r != "" {
		out = append(out, r)
	}
	return out, days
}

func dockUsageDayOf(d state.ContextDay) dockUsageDay {
	label := d.Day
	if t, err := time.Parse(time.DateOnly, d.Day); err == nil {
		label = t.Format("Mon 2 Jan")
	}
	return dockUsageDay{Day: label, Lowest: groupDigits(d.Lowest), Highest: groupDigits(d.Highest), Last: groupDigits(d.Last), Window: groupDigits(d.WindowTokens), Estimated: d.Estimated}
}

func dockUsageResets(s savingsStatus) string {
	r := s.Resets
	if r.Availability != "recorded" {
		return ""
	}
	if len(r.Items) == 0 {
		if s.resetHistoryPartial() {
			return "No session resets appear in the available history this week."
		}
		return "No session resets this week."
	}
	parts := []string{}
	for i, x := range r.Items {
		if i >= dockUsageMaxResets {
			parts = append(parts, fmt.Sprintf("and %s more", dockUsageCountOf(len(r.Items)-i, "", "")))
			break
		}
		by := "from a terminal"
		if x.By == "thread" {
			by = "in the thread"
		}
		parts = append(parts, fmt.Sprintf("%s, run %s, %s", x.At.UTC().Format("Mon 2 Jan 15:04 UTC"), by, dockUsageBeforeAfter(x.Before, x.After)))
	}
	return dockUsageAtLeast(s.resetHistoryPartial(), true) + dockUsageCount(len(r.Items), "session reset", "session resets") + ": " + strings.Join(parts, "; ") + "."
}

func dockUsageBeforeAfter(before, after *state.ContextReading) string {
	switch {
	case before != nil && after != nil:
		return groupDigits(before.UsedTokens) + " tokens before and " + groupDigits(after.UsedTokens) + " after"
	case before != nil:
		return groupDigits(before.UsedTokens) + " tokens before, size after not recorded"
	case after != nil:
		return "size before not recorded, " + groupDigits(after.UsedTokens) + " tokens after"
	}
	return "sizes before and after not recorded"
}

func dockUsageCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return groupDigits(int64(n)) + " " + many
}

func dockUsageCountOf(n int, one, many string) string {
	return strings.TrimSpace(dockUsageCount(n, one, many))
}

func dockUsageAtLeast(partial, capital bool) string {
	switch {
	case !partial:
		return ""
	case capital:
		return "At least "
	}
	return "at least "
}
