package cortexusage

import (
	"sort"
	"time"
)

const (
	ReportVersion    = 1
	DefaultNeverDays = 30
	DefaultTop       = 5
)

type ReportOptions struct {
	Since     time.Time
	NeverDays int
	Top       int
	Private   bool
}

type SessionSummary struct {
	Total        int `json:"total"`
	CortexFirst  int `json:"cortexFirst"`
	HistoryFirst int `json:"historyFirst"`
	NotObserved  int `json:"notObserved"`
}

type QueryCount struct {
	Query string `json:"query"`
	Count int    `json:"count"`
}

type RecallSummary struct {
	Queries        int          `json:"queries"`
	ZeroHit        int          `json:"zeroHit"`
	Unparsed       int          `json:"unparsed"`
	ZeroHitQueries []QueryCount `json:"zeroHitQueries,omitempty"`
}

type RecordCount struct {
	ID       string `json:"id"`
	Returned int    `json:"returned"`
	Opened   int    `json:"opened"`
}

func (r RecordCount) total() int { return r.Returned + r.Opened }

type NeverRetrieved struct {
	Days          int      `json:"days"`
	WindowCovered bool     `json:"windowCovered"`
	Records       []string `json:"records"`
}

type ObligationSummary struct {
	DueCalls  int `json:"dueCalls"`
	Unparsed  int `json:"unparsed"`
	Surfaced  int `json:"surfaced"`
	Resolved  int `json:"resolved"`
	StillOpen int `json:"stillListed"`
}

type Report struct {
	Version        int               `json:"reportVersion"`
	Since          *time.Time        `json:"since,omitempty"`
	FirstEvent     *time.Time        `json:"firstEvent,omitempty"`
	LastEvent      *time.Time        `json:"lastEvent,omitempty"`
	Events         int               `json:"events"`
	IndexReads     int               `json:"indexReads"`
	Opens          int               `json:"opens"`
	HistoryReads   int               `json:"historyReads"`
	Sessions       SessionSummary    `json:"sessions"`
	Recall         RecallSummary     `json:"recall"`
	MostRetrieved  []RecordCount     `json:"mostRetrieved"`
	LeastRetrieved []RecordCount     `json:"leastRetrieved"`
	NeverRetrieved NeverRetrieved    `json:"neverRetrieved"`
	Obligations    ObligationSummary `json:"obligations"`
}

func BuildReport(all []Event, records []string, now time.Time, opt ReportOptions) Report {
	if opt.NeverDays <= 0 {
		opt.NeverDays = DefaultNeverDays
	}
	if opt.Top <= 0 {
		opt.Top = DefaultTop
	}
	sorted := append([]Event(nil), all...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })

	var events []Event
	for _, ev := range sorted {
		if opt.Since.IsZero() || !ev.At.Before(opt.Since) {
			events = append(events, ev)
		}
	}
	r := Report{Version: ReportVersion, Events: len(events)}
	if !opt.Since.IsZero() {
		s := opt.Since.UTC()
		r.Since = &s
	}
	if len(events) > 0 {
		first, last := events[0].At.UTC(), events[len(events)-1].At.UTC()
		r.FirstEvent, r.LastEvent = &first, &last
	}
	r.Sessions = summarizeSessions(events)
	r.Recall = summarizeRecall(events, opt.Private)
	counts := map[string]*RecordCount{}
	for _, ev := range events {
		switch ev.Kind {
		case KindIndexRead:
			r.IndexReads++
		case KindHistoryRead:
			r.HistoryReads++
		case KindOpen:
			r.Opens++
			for _, id := range ev.IDs {
				countFor(counts, id).Opened++
			}
		case KindRecall:
			for _, id := range ev.IDs {
				countFor(counts, id).Returned++
			}
		}
	}
	r.MostRetrieved, r.LeastRetrieved = rankRecords(counts, opt.Top)
	r.NeverRetrieved = neverRetrieved(sorted, records, now, opt.NeverDays)
	r.Obligations = summarizeObligations(events)
	return r
}

func countFor(m map[string]*RecordCount, id string) *RecordCount {
	c, ok := m[id]
	if !ok {
		c = &RecordCount{ID: id}
		m[id] = c
	}
	return c
}

func summarizeSessions(events []Event) SessionSummary {
	first := map[string]string{}
	var order []string
	for _, ev := range events {
		if ev.Session == "" {
			continue
		}
		if _, seen := first[ev.Session]; !seen {
			first[ev.Session] = ""
			order = append(order, ev.Session)
		}
		if first[ev.Session] != "" {
			continue
		}
		switch ev.Kind {
		case KindHistoryRead:
			first[ev.Session] = "history"
		case KindIndexRead, KindRecall, KindOpen, KindDue:
			first[ev.Session] = "cortex"
		}
	}
	s := SessionSummary{Total: len(order)}
	for _, id := range order {
		switch first[id] {
		case "cortex":
			s.CortexFirst++
		case "history":
			s.HistoryFirst++
		default:
			s.NotObserved++
		}
	}
	return s
}

func summarizeRecall(events []Event, private bool) RecallSummary {
	var s RecallSummary
	zero := map[string]int{}
	for _, ev := range events {
		if ev.Kind != KindRecall {
			continue
		}
		if ev.Unparsed {
			s.Unparsed++
			continue
		}
		s.Queries++
		if ev.Hits == 0 {
			s.ZeroHit++
			zero[ev.Query]++
		}
	}
	if private {
		for q, n := range zero {
			s.ZeroHitQueries = append(s.ZeroHitQueries, QueryCount{Query: q, Count: n})
		}
		sort.Slice(s.ZeroHitQueries, func(i, j int) bool {
			a, b := s.ZeroHitQueries[i], s.ZeroHitQueries[j]
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Query < b.Query
		})
	}
	return s
}

func rankRecords(counts map[string]*RecordCount, top int) (most, least []RecordCount) {
	all := make([]RecordCount, 0, len(counts))
	for _, c := range counts {
		all = append(all, *c)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].total() != all[j].total() {
			return all[i].total() > all[j].total()
		}
		return all[i].ID < all[j].ID
	})
	n := min(top, len(all))
	most = append([]RecordCount{}, all[:n]...)
	least = make([]RecordCount, 0, n)
	for i := len(all) - 1; i >= len(all)-n; i-- {
		least = append(least, all[i])
	}
	return most, least
}

func neverRetrieved(events []Event, records []string, now time.Time, days int) NeverRetrieved {
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	out := NeverRetrieved{Days: days, Records: []string{}}
	out.WindowCovered = len(events) > 0 && !events[0].At.After(cutoff)
	seen := map[string]bool{}
	for _, ev := range events {
		if ev.At.Before(cutoff) || (ev.Kind != KindRecall && ev.Kind != KindOpen) {
			continue
		}
		for _, id := range ev.IDs {
			seen[id] = true
		}
	}
	for _, id := range records {
		if id != IndexFileName && !seen[id] {
			out.Records = append(out.Records, id)
		}
	}
	sort.Strings(out.Records)
	return out
}

func summarizeObligations(events []Event) ObligationSummary {
	var s ObligationSummary
	lastListed := map[string]int{}
	wakeListed := map[string]bool{}
	var wakeCalls []int
	for i, ev := range events {
		if ev.Kind != KindDue {
			continue
		}
		s.DueCalls++
		if ev.Unparsed {
			s.Unparsed++
			continue
		}
		for _, id := range ev.IDs {
			lastListed[id] = i
			if ev.Cue == CueWake || ev.Cue == CueWakePartial {
				wakeListed[id] = true
			}
		}
		if ev.Cue == CueWake {
			wakeCalls = append(wakeCalls, i)
		}
	}
	s.Surfaced = len(lastListed)
	for id, at := range lastListed {
		if wakeListed[id] && len(wakeCalls) > 0 && wakeCalls[len(wakeCalls)-1] > at {
			s.Resolved++
		}
	}
	s.StillOpen = s.Surfaced - s.Resolved
	return s
}
