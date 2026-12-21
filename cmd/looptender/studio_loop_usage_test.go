package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func studioUsageFixture(t *testing.T) *config.Config {
	t.Helper()
	isolateRoutePlanEnv(t)
	cfg, err := config.Load(registryConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func checkStudioUsage(t *testing.T, cfg *config.Config, want studioLoopUsage) {
	t.Helper()
	root := filepath.Dir(cfg.Loop.StateDir)
	before := treeDigest(t, root)
	got := studioLoopUsageOf(cfg, dockNow.In(time.FixedZone("example", 13*3600)))
	if treeDigest(t, root) != before {
		t.Fatal("usage changed the loop's files")
	}
	want.Period = "2030-02-26 – 2030-03-04 UTC"
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unexpected usage JSON %s", raw)
	}
	if _, present := fields["days"]; present != (len(want.Days) > 0) {
		t.Fatalf("unexpected daily field in %s", raw)
	}
	delete(fields, "days")
	if len(fields) != 6 {
		t.Fatalf("unexpected usage fields in %s", raw)
	}
	for _, key := range []string{"period", "silent", "withheld", "sent", "context", "history"} {
		var value string
		if err := json.Unmarshal(fields[key], &value); err != nil || len(value) >= 256 || (value == "" && key != "history") {
			t.Errorf("invalid %s in %s", key, raw)
		}
	}
}

func TestStudioLoopUsageClassicParity(t *testing.T) {
	cfg := studioUsageFixture(t)
	dir := cfg.Loop.StateDir
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "private-missing-task.txt"), []byte("fictional-private-goal"), 0600); err != nil {
		t.Fatal(err)
	}
	var st state.File
	st.NoteContext(st.Target(), state.ContextReading{At: usageAt(4), UsedTokens: 12000, WindowTokens: 200000})
	st.NoteContext(st.Target(), state.ContextReading{At: usageAt(1), UsedTokens: 48000, WindowTokens: 200000})
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	appendTimelineRecord(t, dir, savingsTick(usageAt(4), "none", "idle"))
	appendTimelineRecord(t, dir, savingsTick(usageAt(3), "none", "child_busy"))
	appendTimelineRecord(t, dir, savingsSeen(savingsTick(usageAt(2), "none", "limit_wait"), "limited"))
	appendTimelineRecord(t, dir, savingsTick(usageAt(1), "wake", "idle"))
	want := studioLoopUsage{
		Silent: "3", Withheld: "2", Sent: "1",
		Context: "48,000 of 200,000 tokens (24%), reported by BB, read 1 h ago",
		Days:    []dockUsageDay{{Day: "Mon 4 Mar", Lowest: "12,000", Highest: "48,000", Last: "48,000", Window: "200,000"}},
	}
	checkStudioUsage(t, cfg, want)
	st.Context.Latest.Estimated = true
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	want.Context = "48,000 of 200,000 tokens (24%), estimated by BB, read 1 h ago"
	checkStudioUsage(t, cfg, want)
	st.ActiveTarget = "private-other-route"
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	want.Context = "Unavailable"
	want.Days = nil
	checkStudioUsage(t, cfg, want)
}

func TestStudioLoopUsageRollupCoverage(t *testing.T) {
	cfg := studioUsageFixture(t)
	dir := cfg.Loop.StateDir
	appendTimelineRecord(t, dir, savingsTick(usageAt(1), "wake", "idle"))
	j, err := incident.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := usageAt(24)
	j.Pruned.Key = incident.TierPruned{Count: 1, NewestAt: &at}
	j.Dropped++
	j.NextSequence++
	j.Records[0].Sequence++
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, incident.FileName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	r := &state.ActivityRollup{Version: state.ActivityRollupVersion, Since: usageAt(168), LastAt: usageAt(2),
		Days: []state.ActivityRollupDay{{Day: dockNow.Format(time.DateOnly), ChecksSentNothing: map[string]int{"private-reason": 1, "idle": 5}, WithheldWakes: map[string]int{"idle": 5}}}}
	if err := state.SaveActivityRollup(dir, r); err != nil {
		t.Fatal(err)
	}
	want := studioLoopUsage{Silent: "At least 6", Withheld: "At least 5", Sent: "At least 1", Context: "Unavailable", History: "Some check history is missing."}
	checkStudioUsage(t, cfg, want)
	r.LastAt = usageAt(1)
	r.Days[0].Sends = map[string]int{"wake": 2}
	if err := state.SaveActivityRollup(dir, r); err != nil {
		t.Fatal(err)
	}
	want.Silent, want.Withheld, want.Sent = "6", "5", "2"
	checkStudioUsage(t, cfg, want)
	for _, unknown := range []int{1, 0} {
		r.Days[0].Sends["private-kind"] = unknown
		if err := state.SaveActivityRollup(dir, r); err != nil {
			t.Fatal(err)
		}
		expected := want
		if unknown > 0 {
			expected.Silent, expected.Withheld, expected.Sent = "At least 6", "At least 5", "At least 2"
		}
		checkStudioUsage(t, cfg, expected)
		var device studioActivityCounts
		if !device.include(j, r, dockNow.Truncate(24*time.Hour).AddDate(0, 0, 1-savingsDays), dockNow) || device.Sent != 2 || device.ActivityPartial != (unknown > 0) {
			t.Errorf("unknown sends %d: %+v", unknown, device)
		}
	}
	r.Days = []state.ActivityRollupDay{{Day: dockNow.Format(time.DateOnly), Sends: map[string]int{"wake": math.MaxInt}}}
	if err := state.SaveActivityRollup(dir, r); err != nil {
		t.Fatal(err)
	}
	want.Silent, want.Withheld, want.Sent = "0", "0", groupDigits(math.MaxInt)
	checkStudioUsage(t, cfg, want)
	r.Days[0].Day = at.Format(time.DateOnly)
	if err := state.SaveActivityRollup(dir, r); err != nil {
		t.Fatal(err)
	}
	want.Silent, want.Withheld, want.Sent = "At least 0", "At least 0", "At least 1"
	checkStudioUsage(t, cfg, want)
	if err := os.WriteFile(filepath.Join(dir, state.ActivityRollupFileName), []byte("private-invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	checkStudioUsage(t, cfg, want)
}

func TestStudioLoopUsageMissingAndCorrupt(t *testing.T) {
	cfg := studioUsageFixture(t)
	dir := cfg.Loop.StateDir
	missing := studioLoopUsage{Silent: "Unavailable", Withheld: "Unavailable", Sent: "Unavailable", Context: "Unavailable", History: "Check history unavailable."}
	checkStudioUsage(t, cfg, missing)
	appendTimelineRecord(t, dir, savingsTick(usageAt(1), "wake", "idle"))
	checkStudioUsage(t, cfg, studioLoopUsage{Silent: "0", Withheld: "0", Sent: "1", Context: "Unavailable"})
	if err := os.Remove(filepath.Join(dir, incident.FileName)); err != nil {
		t.Fatal(err)
	}
	var st state.File
	st.NoteContext(st.Target(), state.ContextReading{At: usageAt(1), UsedTokens: 48000, WindowTokens: 200000})
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	contextOnly := missing
	contextOnly.Days = []dockUsageDay{{Day: "Mon 4 Mar", Lowest: "48,000", Highest: "48,000", Last: "48,000", Window: "200,000"}}
	contextOnly.Context = "48,000 of 200,000 tokens (24%), reported by BB, read 1 h ago"
	checkStudioUsage(t, cfg, contextOnly)
	empty, err := incident.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, incident.FileName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	checkStudioUsage(t, cfg, studioLoopUsage{Silent: "0", Withheld: "0", Sent: "0", Context: contextOnly.Context, Days: contextOnly.Days})
	appendTimelineRecord(t, dir, savingsTick(usageAt(1), "wake", "idle"))
	if err := os.WriteFile(filepath.Join(dir, state.FileName), []byte("private-invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	checkStudioUsage(t, cfg, studioLoopUsage{Silent: "0", Withheld: "0", Sent: "1", Context: "Unavailable"})
	if err := os.WriteFile(filepath.Join(dir, incident.FileName), []byte("private-invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	checkStudioUsage(t, cfg, missing)
}

func TestStudioLoopUsageStaleRollup(t *testing.T) {
	from := time.Date(2030, 2, 26, 0, 0, 0, 0, time.UTC)
	yesterday := usageAt(24)
	for _, tc := range []struct {
		name  string
		last  time.Time
		ticks []time.Time
		sent  string
	}{
		{"before period", usageAt(10 * 24), []time.Time{from, usageAt(1)}, "At least 2"},
		{"no trailing tick", usageAt(10 * 24), nil, "At least 0"},
		{"unknown last check", time.Time{}, []time.Time{from, usageAt(1)}, "At least 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := studioUsageFixture(t)
			dir := cfg.Loop.StateDir
			appendTimelineRecord(t, dir, savingsTick(usageAt(8*24), "wake", "idle"))
			for _, at := range tc.ticks {
				appendTimelineRecord(t, dir, savingsTick(at, "wake", "idle"))
			}
			j, err := incident.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			j.Pruned.Routine = incident.TierPruned{Count: 1, NewestAt: &yesterday}
			j.Dropped++
			j.NextSequence++
			if len(tc.ticks) > 0 {
				j.Records[len(j.Records)-1].Sequence++
			}
			raw, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, incident.FileName), raw, 0600); err != nil {
				t.Fatal(err)
			}
			r := &state.ActivityRollup{Version: state.ActivityRollupVersion, Since: usageAt(11 * 24), LastAt: tc.last}
			if tc.last.IsZero() {
				r.Days = []state.ActivityRollupDay{{Day: from.Format(time.DateOnly), Sends: map[string]int{"wake": 1}}}
			}
			if err := state.SaveActivityRollup(dir, r); err != nil {
				t.Fatal(err)
			}
			checkStudioUsage(t, cfg, studioLoopUsage{Silent: "At least 0", Withheld: "At least 0", Sent: tc.sent, Context: "Unavailable", History: "Some check history is missing."})
		})
	}
}

func TestStudioLoopUsageOverflowKeepsJournal(t *testing.T) {
	at := usageAt(24)
	j := incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: incident.Pruned{Condition: incident.TierPruned{Count: 1, NewestAt: &at}}, Records: []incident.Record{savingsTick(usageAt(1), "wake", "idle")}}
	for _, tc := range []struct {
		name             string
		yesterday, today state.ActivityRollupDay
	}{
		{"same kind", state.ActivityRollupDay{Sends: map[string]int{"wake": math.MaxInt}}, state.ActivityRollupDay{}},
		{"different kinds", state.ActivityRollupDay{Sends: map[string]int{"handoff": math.MaxInt}}, state.ActivityRollupDay{}},
		{"several dates", state.ActivityRollupDay{Sends: map[string]int{"wake": math.MaxInt - 1}}, state.ActivityRollupDay{Sends: map[string]int{"handoff": 1}}},
		{"several reasons", state.ActivityRollupDay{ChecksSentNothing: map[string]int{"idle": math.MaxInt, "paused": 1}}, state.ActivityRollupDay{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.yesterday.Day = at.Format(time.DateOnly)
			tc.today.Day = dockNow.Format(time.DateOnly)
			r := &state.ActivityRollup{Since: usageAt(168), LastAt: usageAt(1), Days: []state.ActivityRollupDay{tc.yesterday, tc.today}}
			s := describeSavings(&j, savingsSpaced{}, r, nil, contextStatus{}, dockNow)
			total := dockUsageTotals([]dockUsageInput{{Status: &statusOut{Savings: s}}})
			if *s.Sends.Total != 1 || *s.ChecksSentNothing.Total != 0 || !s.activityHistory().Partial || !strings.Contains(total[0], "at least 1 message sent") {
				t.Errorf("unrepresentable summary changed the journal count: %q", total)
			}
		})
	}
}
