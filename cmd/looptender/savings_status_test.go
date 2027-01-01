package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

var savingsNow = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

func savingsTick(at time.Time, action, cause string) incident.Record {
	return incident.Record{Kind: "tick", CheckStartedAt: at, Action: action, Cause: cause, Outcome: "succeeded", TurnRetry: "none",
		Observation:   incident.Observation{Availability: "observed", State: "idle"},
		ControlBefore: &incident.Controls{Enabled: true}, ControlAfter: &incident.Controls{Enabled: true}}
}

func savingsSeen(r incident.Record, state string) incident.Record {
	r.Observation.State = state
	return r
}

func savingsWith(r incident.Record, change func(*incident.Record)) incident.Record {
	change(&r)
	return r
}

func TestSavingsCountsFromTheirRecords(t *testing.T) {
	in := savingsNow.Add(-time.Hour)
	cases := []struct {
		name              string
		r                 incident.Record
		withheld, nothing map[string]int
		sends             map[string]int
		partial           []string
	}{
		{"idle check sent nothing", savingsTick(in, "none", "idle"), map[string]int{"idle": 1}, map[string]int{"idle": 1}, nil, nil},
		{"working session left alone", savingsSeen(savingsTick(in, "none", "active"), "active"), nil, map[string]int{"active": 1}, nil, nil},
		{"held-back nudge", savingsSeen(savingsTick(in, "nudge", "nudge_held"), "active"), nil, map[string]int{"nudge_held": 1}, nil, nil},
		{"limit wait", savingsSeen(savingsTick(in, "none", "limit_wait"), "limited"), nil, map[string]int{"limit_wait": 1}, nil, nil},
		{"provider retrying", savingsSeen(savingsTick(in, "none", "retrying"), "error"), nil, map[string]int{"retrying": 1}, nil, nil},
		{"idle with child work running", savingsTick(in, "none", "child_busy"), map[string]int{"child_busy": 1}, map[string]int{"child_busy": 1}, nil, nil},
		{"no observation state", savingsSeen(savingsTick(in, "none", "idle"), ""), nil, map[string]int{"idle": 1}, nil, nil},
		{"observation unavailable", savingsWith(savingsTick(in, "none", "network_down"), func(r *incident.Record) {
			r.Observation = incident.Observation{Availability: "unavailable", State: "idle"}
		}),
			nil, map[string]int{"network_down": 1}, nil, nil},
		{"paused: a hold, not withheld", savingsWith(savingsTick(in, "none", "paused"), func(r *incident.Record) { r.ControlBefore.Paused = true }),
			nil, map[string]int{"paused": 1}, nil, nil},
		{"awaiting a person", savingsTick(in, "await_user", "stall_limit"), nil, map[string]int{"stall_limit": 1}, nil, nil},
		{"hold cause with an enabled gate", savingsTick(in, "none", "completed"), nil, map[string]int{"completed": 1}, nil, nil},
		{"no control record", savingsWith(savingsTick(in, "none", "idle"), func(r *incident.Record) { r.ControlBefore = nil }), nil, map[string]int{"idle": 1}, nil, nil},
		{"wake sent", savingsTick(in, "wake", "idle"), nil, nil, map[string]int{"wake": 1}, nil},
		{"a refused wake is not a send", savingsTick(in, "wake", "start_refused"), nil, map[string]int{"start_refused": 1}, nil, nil},
		{"nudge sent", savingsTick(in, "nudge", "stall"), nil, nil, map[string]int{"nudge": 1}, nil},
		{"re-prompt sent", savingsTick(in, "reprompt", "other"), nil, nil, map[string]int{"reprompt": 1}, nil},
		{"failed turn retried by BB", savingsWith(savingsTick(in, "reprompt", "other"), func(r *incident.Record) { r.TurnRetry = "retried" }), nil, nil, map[string]int{"turn_retry": 1}, nil},
		{"handoff", savingsTick(in, "handoff", "limit_wait"), nil, nil, map[string]int{"handoff": 1}, nil},
		{"switch-back", savingsTick(in, "switch_back", "idle"), nil, nil, map[string]int{"switch_back": 1}, nil},
		{"a failed wake is neither", savingsWith(savingsTick(in, "wake", "idle"), func(r *incident.Record) { r.Outcome = "failed" }), nil, nil, nil, nil},
		{"a dry run executed nothing", savingsWith(savingsTick(in, "wake", "idle"), func(r *incident.Record) { r.DryRun, r.Outcome = true, "dry_run" }), nil, nil, nil, nil},
		{"before the period", savingsTick(time.Date(2026, 11, 9, 23, 59, 0, 0, time.UTC), "none", "idle"), nil, nil, nil, nil},
		{"first minute of the period", savingsTick(time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), "none", "idle"), map[string]int{"idle": 1}, map[string]int{"idle": 1}, nil, nil},
		{"folded checks inside the period", savingsWith(savingsTick(in, "none", "idle"), func(r *incident.Record) {
			r.Collapsed = &incident.Collapsed{Count: 3, FirstAt: in.Add(-3 * time.Hour), LastAt: in.Add(-time.Hour)}
		}), map[string]int{"idle": 4}, map[string]int{"idle": 4}, nil, nil},
		{"folded checks that began before the period", savingsWith(savingsTick(in, "none", "idle"), func(r *incident.Record) {
			r.Collapsed = &incident.Collapsed{Count: 3, FirstAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), LastAt: in.Add(-time.Hour)}
		}), map[string]int{"idle": 2}, map[string]int{"idle": 2}, nil, []string{"collapsed_span"}},
		{"a control save is not a check", incident.Record{Kind: "control", ControlChange: &incident.ControlChange{Operation: "pause", SaveObservedAt: in}}, nil, nil, nil, nil},
	}
	reasons := func(c savingsCounts) map[string]int {
		m := map[string]int{}
		for _, r := range c.ByReason {
			m[r.Reason] = r.Count
		}
		return m
	}
	kinds := func(s savingsSends) map[string]int {
		m := map[string]int{}
		for _, k := range s.ByKind {
			m[k.Kind] = k.Count
		}
		return m
	}
	orEmpty := func(m map[string]int) map[string]int {
		if m == nil {
			return map[string]int{}
		}
		return m
	}
	for _, c := range cases {
		got := describeSavings(&incident.Journal{Records: []incident.Record{c.r}}, savingsSpaced{}, nil, nil, contextStatus{Availability: "unavailable"}, savingsNow)
		if !reflect.DeepEqual(reasons(got.WithheldWakes), orEmpty(c.withheld)) || !reflect.DeepEqual(reasons(got.ChecksSentNothing), orEmpty(c.nothing)) || !reflect.DeepEqual(kinds(got.Sends), orEmpty(c.sends)) {
			t.Errorf("%s: withheld %v, nothing %v, sends %v", c.name, reasons(got.WithheldWakes), reasons(got.ChecksSentNothing), kinds(got.Sends))
		}
		if want := append([]string{}, c.partial...); !reflect.DeepEqual(got.History.PartialReasons, want) || got.History.Partial != (len(want) > 0) {
			t.Errorf("%s: partial %v %v", c.name, got.History.Partial, got.History.PartialReasons)
		}
	}
}

func TestSavingsPhrasesFromTheirRecords(t *testing.T) {
	in := savingsNow.Add(-time.Hour)
	reading := func(used int64, at time.Time) state.ContextReading {
		return state.ContextReading{UsedTokens: used, WindowTokens: 200_000, Estimated: true, At: at}
	}
	var f state.File
	f.NoteContext("primary", reading(90_000, time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)))
	f.NoteContext("primary", reading(20_000, time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)))
	f.NoteContext("primary", reading(60_000, in.Add(-2*time.Hour)))
	f.NoteContext("primary", reading(10_000, in.Add(-time.Minute)))
	journal := &incident.Journal{SchemaVersion: incident.SchemaVersion, Records: []incident.Record{
		savingsTick(in.Add(-3*time.Hour), "wake", "idle"),
		savingsSeen(savingsTick(in.Add(-2*time.Hour), "none", "active"), "active"),
		savingsTick(in.Add(-100*time.Minute), "none", "idle"),
		savingsTick(in.Add(-90*time.Minute), "none", "child_busy"),
		savingsWith(savingsTick(in.Add(-80*time.Minute), "none", "paused"), func(r *incident.Record) { r.ControlBefore.Paused = true }),
		savingsSeen(savingsTick(in.Add(-70*time.Minute), "nudge", "nudge_held"), "active"),
		{Kind: "control", ControlChange: &incident.ControlChange{Operation: sessionResetByTerminal, SaveObservedAt: in.Add(-30 * time.Minute)}},
		savingsTick(in.Add(-10*time.Minute), "nudge", "stall"),
	}}
	ctx := describeContext(f.Context, "primary", true, savingsNow)
	got := describeSavings(journal, savingsSpaced{}, nil, f.Context, ctx, savingsNow)
	want := []string{
		"counts:    last 7 UTC days, from looptender's records; not measured savings; diagnostic only, no decision uses it",
		"  withheld wakes: 2 checks (the session idle and the loop not held; compared with a timer that sends at every check): 1 child_busy, 1 idle",
		"  spaced wakes: unavailable; no record of spaced wakes is kept yet",
		"  checks that sent nothing: 5 checks (holds included): 1 active, 1 child_busy, 1 idle, 1 nudge_held, 1 paused",
		"  sends: 2 sends: 1 wake, 1 nudge",
		"  context window now: 10,000 of 200,000 tokens (5%), estimated by BB, read 1 h 1 min ago",
		"  session resets: 2026-11-16T10:30:00Z by terminal, before 60,000 tokens, after 10,000 tokens",
		"  token savings unavailable; context size and withheld checks do not measure token consumption or subscription allowance; cache reuse and provider accounting are unknown",
	}
	if !reflect.DeepEqual(got.Lines, want) {
		t.Fatalf("lines:\n%s\nwant:\n%s", strings.Join(got.Lines, "\n"), strings.Join(want, "\n"))
	}
	e := got.Estimate
	if e.Label != "estimate" || e.Availability != "unavailable" || e.Reason != "consumption_not_measured" || *e.WithheldWakes != 2 || *e.LowestReading != 10_000 || *e.HighestReading != 60_000 ||
		e.LowTokens != nil || e.HighTokens != nil || !e.Estimated || e.Baseline != savingsBaseline {
		t.Fatalf("estimate: %+v", e)
	}
	if got.Period.From != time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC) || got.Period.Days != 7 || got.Version != 1 {
		t.Fatalf("period: %+v version %d", got.Period, got.Version)
	}
	if r := got.Resets.Items; len(r) != 1 || r[0].By != "terminal" || r[0].Before.UsedTokens != 60_000 || r[0].After.UsedTokens != 10_000 {
		t.Fatalf("resets: %+v", r)
	}
	if got.SpacedWakes.Availability != "unavailable" || got.SpacedWakes.Reason != "not_recorded" || got.SpacedWakes.Total != nil {
		t.Fatalf("spaced wakes: %+v", got.SpacedWakes)
	}
}

func TestSavingsAbsentWhenNotRecorded(t *testing.T) {
	none := contextStatus{Availability: "unavailable", Reason: "not_recorded", Text: "unavailable; BB has not given a reading for this thread at a check yet"}

	unreadable := describeSavings(nil, savingsSpaced{}, nil, nil, none, savingsNow)
	for name, c := range map[string]savingsCounts{"withheld": unreadable.WithheldWakes, "nothing": unreadable.ChecksSentNothing} {
		if c.Availability != "unavailable" || c.Reason != "record_unreadable" || c.Total != nil {
			t.Errorf("unreadable history, %s: %+v", name, c)
		}
	}
	if unreadable.Sends.Total != nil || unreadable.Resets.Availability != "unavailable" || unreadable.Estimate.Availability != "unavailable" || unreadable.Estimate.LowTokens != nil {
		t.Errorf("unreadable history: %+v %+v %+v", unreadable.Sends, unreadable.Resets, unreadable.Estimate)
	}

	var f state.File
	f.NoteContext("primary", state.ContextReading{UsedTokens: 50_000, WindowTokens: 200_000, Estimated: true, At: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})
	j := &incident.Journal{SchemaVersion: incident.SchemaVersion, Records: []incident.Record{savingsTick(savingsNow.Add(-time.Hour), "none", "idle")}}
	old := describeSavings(j, savingsSpaced{}, nil, f.Context, none, savingsNow)
	if e := old.Estimate; e.Availability != "unavailable" || e.Reason != "no_readings" || e.LowTokens != nil || e.HighTokens != nil || e.WithheldWakes != nil {
		t.Fatalf("estimate without a reading in the period: %+v", e)
	}
	if *old.WithheldWakes.Total != 1 || old.Resets.Text != "none in the period" || len(old.Resets.Items) != 0 {
		t.Fatalf("counts: %+v resets %+v", old.WithheldWakes, old.Resets)
	}
	if old.ContextNow.Availability != "unavailable" || old.ContextNow.UsedTokens != nil {
		t.Fatalf("context window now: %+v", old.ContextNow)
	}

	pruned := savingsNow.Add(-24 * time.Hour)
	j.Pruned.Routine = incident.TierPruned{Count: 5, NewestAt: &pruned}
	floor := describeSavings(j, savingsSpaced{}, nil, nil, none, savingsNow)
	if !floor.History.Partial || !reflect.DeepEqual(floor.History.PartialReasons, []string{"history_pruned"}) || !strings.HasPrefix(floor.WithheldWakes.Text, "at least 1 check ") {
		t.Fatalf("pruned: %+v %q", floor.History, floor.WithheldWakes.Text)
	}
	j.Pruned.Routine = incident.TierPruned{}
	j.Dropped = 2
	if d := describeSavings(j, savingsSpaced{}, nil, nil, none, savingsNow); !reflect.DeepEqual(d.History.PartialReasons, []string{"history_dropped"}) {
		t.Fatalf("dropped: %+v", d.History)
	}
}

func TestSavingsWordsStayHonest(t *testing.T) {
	var f state.File
	f.NoteContext("primary", state.ContextReading{UsedTokens: 40_000, WindowTokens: 200_000, At: savingsNow.Add(-time.Hour)})
	j := &incident.Journal{SchemaVersion: incident.SchemaVersion, Records: []incident.Record{savingsTick(savingsNow.Add(-time.Hour), "none", "idle")}}
	s := describeSavings(j, savingsSpaced{}, nil, f.Context, describeContext(f.Context, "primary", true, savingsNow), savingsNow)
	b, _ := json.Marshal(s)
	all := strings.ToLower(string(b))
	for _, banned := range []string{"$", "usd", "cost", "money", "dollar", "chat", "saved", "headline", "tokens not spent", "tokens not re-read", "lowtokens", "hightokens"} {
		if strings.Contains(all, banned) {
			t.Errorf("savings mentions %q: %s", banned, all)
		}
	}
	last := s.Lines[len(s.Lines)-1]
	if !strings.HasPrefix(last, "  token savings unavailable;") || !strings.Contains(last, "cache reuse") || !strings.Contains(last, "subscription allowance") {
		t.Fatalf("estimate line: %q", last)
	}
}

func TestSavingsSpacedWakesFromTheirRecord(t *testing.T) {
	cases := []struct {
		name, json, avail, reason string
		total                     int
		text                      string
	}{
		{"absent", `{"target":"primary"}`, "unavailable", "not_recorded", 0, "unavailable; no record of spaced wakes is kept yet"},
		{"null", `{"idleSpacedDays":null}`, "unavailable", "not_recorded", 0, "unavailable; no record of spaced wakes is kept yet"},
		{"not a list", `{"idleSpacedDays":{"day":"2026-11-16"}}`, "unavailable", "record_unreadable", 0, "unavailable; the record of spaced wakes in state.json could not be read"},
		{"not a day", `{"idleSpacedDays":[{"day":"yesterday","counts":{"idle_unchanged":2}}]}`, "unavailable", "record_unreadable", 0, "unavailable; the record of spaced wakes in state.json could not be read"},
		{"negative count", `{"idleSpacedDays":[{"day":"2026-11-16","counts":{"idle_unchanged":-1}}]}`, "unavailable", "record_unreadable", 0, "unavailable; the record of spaced wakes in state.json could not be read"},
		{"a fractional count", `{"idleSpacedDays":[{"day":"2026-11-16","counts":{"idle_unchanged":1.5}}]}`, "unavailable", "record_unreadable", 0, "unavailable; the record of spaced wakes in state.json could not be read"},
		{"days in and out of the period", `{"idleSpacedDays":[{"day":"2026-11-09","counts":{"idle_unchanged":40}},{"day":"2026-11-10","counts":{"idle_unchanged":3}},{"day":"2026-11-16","counts":{"idle_unchanged":2,"new_code":1}}]}`,
			"recorded", "", 6, "6 checks (checks at which an idle wake was spaced; compared with a timer that sends at every check): 5 idle_unchanged, 1 new_code"},
		{"recorded, none in the period", `{"idleSpacedDays":[]}`, "recorded", "", 0, "0 checks (checks at which an idle wake was spaced; compared with a timer that sends at every check)"},
	}
	for _, c := range cases {
		got := describeSavings(&incident.Journal{}, parseSavingsSpaced([]byte(c.json)), nil, nil, contextStatus{}, savingsNow).SpacedWakes
		total := 0
		if got.Total != nil {
			total = *got.Total
		}
		if got.Availability != c.avail || got.Reason != c.reason || total != c.total || got.Text != c.text || (c.avail != "recorded") != (got.Total == nil) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	got := describeSavings(&incident.Journal{}, parseSavingsSpaced([]byte(`{"idleSpacedDays":[{"day":"2026-11-16","counts":{"idle_unchanged":2}}]}`)), nil, nil, contextStatus{}, savingsNow)
	if r := got.SpacedWakes.ByReason; len(r) != 1 || r[0].Text != "the session was idle and no commit or tracked-file change was seen (untracked files are not counted)" {
		t.Fatalf("wording: %+v", r)
	}
	if *got.WithheldWakes.Total != 0 || got.Estimate.WithheldWakes != nil {
		t.Fatalf("spaced wakes were added to withheld wakes or the estimate: %+v %+v", got.WithheldWakes, got.Estimate)
	}
	if s := loadSavingsSpaced(t.TempDir()); s.Availability != "not_recorded" {
		t.Fatalf("no state.json: %+v", s)
	}
}

func TestSavingsNeverInfersConsumptionFromContext(t *testing.T) {
	for _, withheld := range []int{0, 1, 1000} {
		for _, estimated := range []bool{false, true} {
			var f state.File
			f.NoteContext("primary", state.ContextReading{UsedTokens: 900_000, WindowTokens: 1_000_000, Estimated: estimated, At: savingsNow.Add(-time.Hour)})
			counts := savingsCounts{Availability: "recorded", Total: &withheld}
			got := savingsEstimateOf(counts, false, f.Context, savingsNow.Add(-24*time.Hour), savingsNow)
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if got.Availability != "unavailable" || got.Reason != "consumption_not_measured" || got.LowTokens != nil || got.HighTokens != nil || strings.Contains(string(b), `"lowTokens"`) || strings.Contains(string(b), `"highTokens"`) {
				t.Fatalf("occupancy became consumption: %s", b)
			}
			if got.LowestReading == nil || *got.LowestReading != 900_000 || *got.WithheldWakes != withheld {
				t.Fatalf("lost independent diagnostics: %+v", got)
			}
		}
	}
}

func TestSavingsUsesDurableRollupWhenHistoryPruned(t *testing.T) {
	none := contextStatus{Availability: "unavailable", Reason: "not_recorded"}
	prunedAt := savingsNow.Add(-24 * time.Hour)
	j := &incident.Journal{
		Pruned: incident.Pruned{Routine: incident.TierPruned{Count: 40, NewestAt: &prunedAt}},
		Records: []incident.Record{
			savingsWith(savingsTick(savingsNow.Add(-2*time.Hour), "none", "idle"), func(r *incident.Record) {
				r.Collapsed = &incident.Collapsed{Count: 5, FirstAt: time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC), LastAt: savingsNow.Add(-3 * time.Hour)}
			}),
		},
	}
	rollup := &state.ActivityRollup{
		Version: state.ActivityRollupVersion,
		Since:   time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC),
		LastAt:  savingsNow.Add(-time.Hour),
		Days: []state.ActivityRollupDay{
			{
				Day:               "2026-11-09",
				Sends:             map[string]int{"wake": 99},
				WithheldWakes:     map[string]int{"idle": 99},
				ChecksSentNothing: map[string]int{"idle": 99},
				ContextBlocks:     9,
				ContextBytes:      9000,
			},
			{
				Day:               "2026-11-10",
				Sends:             map[string]int{"wake": 2},
				WithheldWakes:     map[string]int{"idle": 30},
				ChecksSentNothing: map[string]int{"idle": 30, "paused": 4},
				ContextBlocks:     2,
				ContextBytes:      1024,
			},
			{
				Day:               "2026-11-16",
				Sends:             map[string]int{"turn_retry": 1},
				WithheldWakes:     map[string]int{"child_busy": 11, "idle": 1},
				ChecksSentNothing: map[string]int{"child_busy": 11, "idle": 1},
				ContextBlocks:     1,
				ContextBytes:      512,
			},
		},
	}

	conflict := describeSavings(j, savingsSpaced{}, rollup, nil, none, savingsNow)
	if !conflict.activityHistory().Partial || *conflict.WithheldWakes.Total != 43 || *conflict.ChecksSentNothing.Total != 47 {
		t.Errorf("missing endpoint in daily summary: %+v", conflict.WithheldWakes)
	}
	for _, m := range []map[string]int{rollup.Days[2].ChecksSentNothing, rollup.Days[2].WithheldWakes} {
		m["idle"], m["child_busy"] = 2, 10
	}
	got := describeSavings(j, savingsSpaced{}, rollup, nil, none, savingsNow)
	if got.History.Partial || len(got.History.PartialReasons) != 0 {
		t.Fatalf("expected full rollup to clear pruned/collapsed partialness: %+v", got.History)
	}
	if *got.WithheldWakes.Total != 42 || *got.ChecksSentNothing.Total != 46 || *got.Sends.Total != 3 {
		t.Fatalf("unexpected totals: withheld=%d nothing=%d sends=%d", *got.WithheldWakes.Total, *got.ChecksSentNothing.Total, *got.Sends.Total)
	}
	if *got.Sends.ContextBlocks != 3 || *got.Sends.ContextBytes != 1536 {
		t.Fatalf("unexpected context totals: blocks=%d bytes=%d", *got.Sends.ContextBlocks, *got.Sends.ContextBytes)
	}
	if strings.HasPrefix(got.WithheldWakes.Text, "at least ") || strings.HasPrefix(got.Sends.Text, "at least ") {
		t.Fatalf("exact rollup should not say at least: %q %q", got.WithheldWakes.Text, got.Sends.Text)
	}

	jDropped := *j
	jDropped.Dropped = 45
	dropped := describeSavings(&jDropped, savingsSpaced{}, rollup, nil, none, savingsNow)
	if !dropped.History.Partial || !reflect.DeepEqual(dropped.History.PartialReasons, []string{"history_dropped"}) {
		t.Fatalf("history_dropped must remain partial: %+v", dropped.History)
	}
}

func TestSavingsMidWindowRollupCombinesWithoutDoubleCounting(t *testing.T) {
	none := contextStatus{Availability: "unavailable", Reason: "not_recorded"}
	since := time.Date(2026, 11, 13, 14, 0, 0, 0, time.UTC)
	prunedAt := time.Date(2026, 11, 14, 18, 0, 0, 0, time.UTC)
	j := &incident.Journal{
		Pruned: incident.Pruned{Routine: incident.TierPruned{Count: 25, NewestAt: &prunedAt}},
		Records: []incident.Record{
			savingsWith(savingsTick(time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC), "wake", "idle"), func(r *incident.Record) {
				r.ContextBytes = 200
			}),
			savingsTick(time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC), "none", "idle"),
			savingsWith(savingsTick(time.Date(2026, 11, 13, 15, 0, 0, 0, time.UTC), "wake", "idle"), func(r *incident.Record) {
				r.ContextBytes = 300
			}),
			savingsTick(time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC), "none", "idle"),
		},
	}
	rollup := &state.ActivityRollup{
		Version: state.ActivityRollupVersion,
		Since:   since,
		LastAt:  time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC),
		Days: []state.ActivityRollupDay{
			{
				Day:           "2026-11-13",
				Sends:         map[string]int{"wake": 1},
				ContextBlocks: 1,
				ContextBytes:  300,
			},
			{
				Day:               "2026-11-15",
				WithheldWakes:     map[string]int{"idle": 10},
				ChecksSentNothing: map[string]int{"idle": 10},
			},
		},
	}

	got := describeSavings(j, savingsSpaced{}, rollup, nil, none, savingsNow)
	if !got.History.Partial || !reflect.DeepEqual(got.History.PartialReasons, []string{"history_pruned"}) {
		t.Fatalf("mid-window rollup must stay partial: %+v", got.History)
	}
	if *got.Sends.Total != 2 || *got.WithheldWakes.Total != 11 || *got.ChecksSentNothing.Total != 11 {
		t.Fatalf("mid-window counts double-counted or dropped: sends=%d withheld=%d nothing=%d", *got.Sends.Total, *got.WithheldWakes.Total, *got.ChecksSentNothing.Total)
	}
	if *got.Sends.ContextBlocks != 2 || *got.Sends.ContextBytes != 500 {
		t.Fatalf("mid-window context counts: blocks=%d bytes=%d", *got.Sends.ContextBlocks, *got.Sends.ContextBytes)
	}
	if !strings.HasPrefix(got.WithheldWakes.Text, "at least 11 checks ") {
		t.Fatalf("mid-window text should stay at least: %q", got.WithheldWakes.Text)
	}
}

func TestSavingsRollupWithTrailingGapStaysPartial(t *testing.T) {
	none := contextStatus{Availability: "unavailable", Reason: "not_recorded"}
	prunedAt := savingsNow.Add(-48 * time.Hour)
	rollupLast := savingsNow.Add(-2 * time.Hour)
	j := &incident.Journal{
		Pruned: incident.Pruned{Routine: incident.TierPruned{Count: 10, NewestAt: &prunedAt}},
		Records: []incident.Record{
			savingsTick(rollupLast, "none", "idle"),
			savingsTick(savingsNow.Add(-30*time.Minute), "wake", "idle"),
		},
	}
	rollup := &state.ActivityRollup{
		Version: state.ActivityRollupVersion,
		Since:   time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC),
		LastAt:  rollupLast,
		Days: []state.ActivityRollupDay{
			{
				Day:               "2026-11-16",
				WithheldWakes:     map[string]int{"idle": 5},
				ChecksSentNothing: map[string]int{"idle": 5},
			},
		},
	}

	got := describeSavings(j, savingsSpaced{}, rollup, nil, none, savingsNow)
	if !got.History.Partial || !reflect.DeepEqual(got.History.PartialReasons, []string{"history_pruned"}) {
		t.Fatalf("trailing gap must stay partial: %+v", got.History)
	}
	if *got.WithheldWakes.Total != 5 || *got.Sends.Total != 1 {
		t.Fatalf("trailing gap counts: withheld=%d sends=%d", *got.WithheldWakes.Total, *got.Sends.Total)
	}
}

func TestSavingsKeyTierPrunedKeepsHistoryPartialWithExactRollupCounts(t *testing.T) {
	none := contextStatus{Availability: "unavailable", Reason: "not_recorded"}
	prunedAt := savingsNow.Add(-24 * time.Hour)
	j := &incident.Journal{
		Pruned: incident.Pruned{
			Key:     incident.TierPruned{Count: 3, NewestAt: &prunedAt},
			Routine: incident.TierPruned{Count: 40, NewestAt: &prunedAt},
		},
		Records: []incident.Record{
			savingsWith(savingsTick(savingsNow.Add(-2*time.Hour), "none", "idle"), func(r *incident.Record) {
				r.Collapsed = &incident.Collapsed{Count: 4, FirstAt: time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC), LastAt: savingsNow.Add(-3 * time.Hour)}
			}),
		},
	}
	rollup := &state.ActivityRollup{
		Version: state.ActivityRollupVersion,
		Since:   time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC),
		LastAt:  savingsNow.Add(-time.Hour),
		Days: []state.ActivityRollupDay{
			{
				Day:               "2026-11-16",
				Sends:             map[string]int{"wake": 2},
				WithheldWakes:     map[string]int{"idle": 15},
				ChecksSentNothing: map[string]int{"idle": 15, "paused": 1},
			},
		},
	}

	got := describeSavings(j, savingsSpaced{}, rollup, nil, none, savingsNow)
	if !got.History.Partial || !reflect.DeepEqual(got.History.PartialReasons, []string{"history_pruned"}) {
		t.Fatalf("key-tier pruning must keep history partial with history_pruned: %+v", got.History)
	}
	if *got.Sends.Total != 2 || *got.WithheldWakes.Total != 15 || *got.ChecksSentNothing.Total != 16 {
		t.Fatalf("unexpected exact rollup counts: sends=%d withheld=%d nothing=%d", *got.Sends.Total, *got.WithheldWakes.Total, *got.ChecksSentNothing.Total)
	}
	if strings.HasPrefix(got.Sends.Text, "at least ") || strings.HasPrefix(got.WithheldWakes.Text, "at least ") || strings.HasPrefix(got.ChecksSentNothing.Text, "at least ") {
		t.Fatalf("rollup counts should be exact without at least prefix: sends=%q withheld=%q nothing=%q", got.Sends.Text, got.WithheldWakes.Text, got.ChecksSentNothing.Text)
	}
	if got.Resets.Availability != "recorded" {
		t.Fatalf("unexpected resets availability: %+v", got.Resets)
	}
}
