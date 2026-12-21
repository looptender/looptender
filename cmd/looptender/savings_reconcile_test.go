package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func TestSavingsCollapsedAcrossRead(t *testing.T) {
	dir := t.TempDir()
	now := savingsNow
	tick := func(at time.Time) incident.Record {
		r := savingsTick(at, "none", "idle")
		r.LimitWaitReport = "none"
		return r
	}
	for _, at := range []time.Time{now.Add(-2 * time.Hour), now.Add(-time.Hour), now.Add(time.Minute)} {
		appendTimelineRecord(t, dir, tick(at))
	}
	j, err := incident.LoadRecorded(dir)
	if err != nil || len(j.Records) != 2 || j.Collapsed != 1 {
		t.Fatalf("expected a folded check, %v records, %d folded, %v", len(j.Records), j.Collapsed, err)
	}
	check := func(want int, partial bool) {
		t.Helper()
		s := describeSavings(&j, savingsSpaced{}, nil, nil, contextStatus{}, now)
		if *s.WithheldWakes.Total != want || *s.ChecksSentNothing.Total != want || s.activityHistory().Partial != partial {
			t.Errorf("recorded %d silent, %d withheld, partial %t, want %d and %t", *s.ChecksSentNothing.Total, *s.WithheldWakes.Total, s.activityHistory().Partial, want, partial)
		}
	}
	check(2, false)
	prunedAt := now.Add(-3 * time.Hour)
	partial := j
	partial.Dropped = 1
	partial.Pruned.Condition = incident.TierPruned{Count: 1, NewestAt: &prunedAt}
	summary := &state.ActivityRollup{Since: now.Add(-8 * 24 * time.Hour), LastAt: now.Add(-2 * time.Hour),
		Days: []state.ActivityRollupDay{{Day: now.Format(time.DateOnly), ChecksSentNothing: map[string]int{"idle": 4}, WithheldWakes: map[string]int{"idle": 4}}}}
	s := describeSavings(&partial, savingsSpaced{}, summary, nil, contextStatus{}, now)
	if !s.activityHistory().Partial || *s.WithheldWakes.Total != 5 {
		t.Errorf("folded check after summary: %+v", s.WithheldWakes)
	}

	j.Records[1].Collapsed = nil
	check(1, false)
	j.Records[1].Collapsed = &incident.Collapsed{Count: 3, FirstAt: now.Add(-time.Hour), LastAt: now.Add(time.Second)}
	check(2, true)
	j.Records[1].Collapsed.FirstAt = now.Add(time.Second)
	check(1, false)
}

func TestSavingsRollupCannotEraseRecordedActivity(t *testing.T) {
	now := savingsNow
	at := now.Add(-time.Hour)
	j := incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: incident.Pruned{Condition: incident.TierPruned{Count: 1, NewestAt: &at}}, Records: []incident.Record{savingsTick(at, "wake", "idle"), savingsTick(now, "none", "idle")}}
	r := &state.ActivityRollup{Since: now.Add(-8 * 24 * time.Hour), LastAt: now, Days: []state.ActivityRollupDay{{Day: now.Format(time.DateOnly), ChecksSentNothing: map[string]int{"idle": 3}, WithheldWakes: map[string]int{"idle": 3}, Sends: map[string]int{"handoff": 1}}}}
	check := func(partial bool) {
		t.Helper()
		s := describeSavings(&j, savingsSpaced{}, r, nil, contextStatus{}, now)
		if *s.Sends.Total != 2 || *s.WithheldWakes.Total != 3 || *s.ChecksSentNothing.Total != 3 || s.activityHistory().Partial != partial || s.History.Partial != partial || s.resetHistoryPartial() {
			t.Errorf("got sends %d withheld %d silent %d partial %t/%t, want 2/3/3 partial %t", *s.Sends.Total, *s.WithheldWakes.Total, *s.ChecksSentNothing.Total, s.activityHistory().Partial, s.History.Partial, partial)
		}
	}
	check(true)
	r.Days[0].Sends["wake"] = 1
	check(false)
	r.Since = now.Add(-2 * time.Hour)
	delete(r.Days[0].Sends, "wake")
	check(true)
}

func TestSavingsRollupDistinctUTCDays(t *testing.T) {
	now := savingsNow
	yesterday := now.Add(-24 * time.Hour)
	j := incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: incident.Pruned{Condition: incident.TierPruned{Count: 1, NewestAt: &yesterday}}, Records: []incident.Record{
		savingsTick(now.Add(-time.Hour), "wake", "idle"),
		savingsTick(now, "none", "idle"),
	}}
	r := &state.ActivityRollup{Since: now.Add(-8 * 24 * time.Hour), LastAt: now, Days: []state.ActivityRollupDay{
		{Day: yesterday.Format(time.DateOnly), Sends: map[string]int{"wake": 1}, ChecksSentNothing: map[string]int{"idle": 2}, WithheldWakes: map[string]int{"idle": 2}},
	}}
	check := func(sent, idle int, partial bool) {
		t.Helper()
		s := describeSavings(&j, savingsSpaced{}, r, nil, contextStatus{}, now)
		if *s.Sends.Total != sent || *s.WithheldWakes.Total != idle || *s.ChecksSentNothing.Total != idle || s.activityHistory().Partial != partial {
			t.Errorf("sends %d withheld %d silent %d partial %t, want %d/%d/%d partial %t", *s.Sends.Total, *s.WithheldWakes.Total, *s.ChecksSentNothing.Total, s.activityHistory().Partial, sent, idle, idle, partial)
		}
	}
	check(2, 3, true)
	r.Days = append(r.Days, state.ActivityRollupDay{Day: now.Format(time.DateOnly), Sends: map[string]int{"wake": 1}, ChecksSentNothing: map[string]int{"idle": 1}, WithheldWakes: map[string]int{"idle": 1}})
	check(2, 3, false)
	j.Records[1].Collapsed = &incident.Collapsed{Count: 4, FirstAt: yesterday, LastAt: now.Add(-time.Minute)}
	check(2, 5, true)
	r.Days[0].ChecksSentNothing["idle"] = 4
	r.Days[0].WithheldWakes["idle"] = 4
	check(2, 6, true)
	r.Days[1].ChecksSentNothing["idle"] = 2
	r.Days[1].WithheldWakes["idle"] = 2
	check(2, 6, false)
}

func TestSavingsRollupWithheldSubset(t *testing.T) {
	now := savingsNow
	at := now.Add(-time.Hour)
	j := incident.Journal{Dropped: 1, Pruned: incident.Pruned{Condition: incident.TierPruned{Count: 1, NewestAt: &at}}, Records: []incident.Record{
		savingsSeen(savingsTick(at, "none", "outside_window"), "active"),
	}}
	r := &state.ActivityRollup{Since: now.Add(-8 * 24 * time.Hour), LastAt: now, Days: []state.ActivityRollupDay{
		{Day: now.Format(time.DateOnly), ChecksSentNothing: map[string]int{"outside_window": 1}, WithheldWakes: map[string]int{"outside_window": 1}},
	}}
	check := func(silent, held int, partial bool) {
		t.Helper()
		s := describeSavings(&j, savingsSpaced{}, r, nil, contextStatus{}, now)
		if *s.WithheldWakes.Total != held || *s.ChecksSentNothing.Total != silent || s.activityHistory().Partial != partial {
			t.Errorf("withheld %d silent %d partial %t, want %d/%d partial %t", *s.WithheldWakes.Total, *s.ChecksSentNothing.Total, s.activityHistory().Partial, held, silent, partial)
		}
	}
	check(2, 1, true)
	j.Records[0].Observation.State = "idle"
	check(1, 1, false)
	r.Days[0].WithheldWakes["outside_window"] = 2
	r.Days[0].ChecksSentNothing["paused"] = 3
	check(4, 1, true)
}

func TestSavingsRollupUnrecognizedSend(t *testing.T) {
	now := savingsNow
	from := now.Truncate(24*time.Hour).AddDate(0, 0, 1-savingsDays)
	at := now.Add(-time.Hour)
	for _, tc := range []struct {
		name         string
		unrecognized int
		recognized   int
		journalWake  bool
		previous     bool
		want         int
		partial      bool
	}{
		{"only unknown", 1, 0, false, false, 0, true},
		{"matched", 1, 2, true, false, 2, true},
		{"retained", 1, 0, true, false, 1, true},
		{"zero unknown", 0, 2, true, false, 2, false},
		{"outside period", 1, 2, true, true, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: incident.Pruned{Condition: incident.TierPruned{Count: 1, NewestAt: &at}}}
			if tc.journalWake {
				j.Records = []incident.Record{savingsTick(at, "wake", "idle")}
			}
			days := []state.ActivityRollupDay{
				{Day: from.AddDate(0, 0, -1).Format(time.DateOnly), Sends: map[string]int{}},
				{Day: now.Format(time.DateOnly), Sends: map[string]int{"wake": tc.recognized}},
			}
			day := 1
			if tc.previous {
				day = 0
			}
			days[day].Sends["private-kind"] = tc.unrecognized
			r := &state.ActivityRollup{Since: from.AddDate(0, 0, -1), LastAt: now, Days: days}
			s := describeSavings(&j, savingsSpaced{}, r, nil, contextStatus{}, now)
			if s.Sends.Total == nil || *s.Sends.Total != tc.want || s.activityHistory().Partial != tc.partial || s.resetHistoryPartial() {
				t.Errorf("sends %+v history %+v", s.Sends, s.History)
			}
			if s.History.Partial != tc.partial || strings.HasPrefix(s.Sends.Text, "at least ") != tc.partial {
				t.Errorf("status %q history %+v", s.Sends.Text, s.History)
			}
			if tc.partial {
				text := dockUsageSends(s)
				if tc.want == 0 && text != "This week's available history shows no messages of a recognized type." || tc.want > 0 && !strings.HasPrefix(text, "At least ") {
					t.Errorf("classic %q", text)
				}
			}
			var c studioActivityCounts
			if !c.include(j, r, from, now) || c.Sent != tc.want || c.ActivityPartial != tc.partial || c.ResetsPartial {
				t.Errorf("device %+v", c)
			}
			raw, err := json.Marshal(s)
			if err != nil || strings.Contains(string(raw), "private-kind") {
				t.Fatal("unrecognized key in status or unreadable result")
			}
			if value, ok := days[day].Sends["private-kind"]; !ok || value != tc.unrecognized || days[1].Sends["wake"] != tc.recognized {
				t.Fatal("mutated source counts")
			}
		})
	}
}
