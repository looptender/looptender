package main

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func TestDockUsageRecoveredChecks(t *testing.T) {
	pruned := incident.TierPruned{Count: 1, NewestAt: usageTime(usageAt(24))}
	journal := incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: incident.Pruned{Key: pruned}}
	rollup := state.ActivityRollup{Version: state.ActivityRollupVersion, Since: usageAt(168), LastAt: usageAt(1),
		Days: []state.ActivityRollupDay{{Day: dockNow.Format(time.DateOnly), ChecksSentNothing: map[string]int{"idle": 5, "paused": 1}, WithheldWakes: map[string]int{"idle": 5}, Sends: map[string]int{"wake": 2}}}}
	recovered := &statusOut{Savings: describeSavings(&journal, savingsSpaced{}, &rollup, nil, contextStatus{}, dockNow)}
	if !recovered.Savings.History.Partial || strings.HasPrefix(recovered.Savings.Sends.Text, "at least") {
		t.Fatal("expected incomplete journal with exact send count")
	}
	missing := usageStatus()
	missing.journalMissing = true
	inputs := []dockUsageInput{{Status: recovered}, {Status: usageStatus()}, {Status: missing}, {}}
	page := buildDockUsagePage(inputs, dockNow, true)
	want := []string{"Across 2 loops this week: 6 checks sent nothing, 5 wakes withheld, 2 messages sent and 0 session resets recorded.",
		"2 loops' histories could not be read and are not counted.", "Some session reset records may be missing."}
	if !slices.Equal(page.Total, want) || dockUsagePicker(inputs) != "5 wakes withheld this week" {
		t.Errorf("totals %q, picker %q", page.Total, dockUsagePicker(inputs))
	}
	loop := page.Loops[0]
	if len(loop.Did) < 3 || len(loop.Brief) < 2 {
		t.Fatal("missing activity details")
	}
	for i, prefix := range []string{"6 checks sent nothing", "5 wakes withheld", "2 messages sent"} {
		if !strings.HasPrefix(loop.Did[i], prefix) {
			t.Errorf("expected %q in %q", prefix, loop.Did[i])
		}
	}
	if strings.Contains(strings.Join(loop.Did, " "), "at least") || !slices.Equal(loop.Brief[:2], loop.Did[1:3]) {
		t.Errorf("detail %q, brief %q", loop.Did, loop.Brief)
	}
	if !slices.Contains(loop.Window, "No session resets appear in the available history this week.") {
		t.Errorf("resets %q", loop.Window)
	}
	journal.Records = []incident.Record{savingsTick(usageAt(0), "wake", "idle")}
	inputs[1].Status = &statusOut{Savings: describeSavings(&journal, savingsSpaced{}, &rollup, nil, contextStatus{}, dockNow)}
	if got := dockUsageTotals(inputs); got[0] != "Across 2 loops this week: at least 12 checks sent nothing, at least 10 wakes withheld, at least 5 messages sent and 0 session resets recorded." || dockUsagePicker(inputs) != "At least 10 wakes withheld this week" {
		t.Errorf("mixed totals %q, picker %q", got, dockUsagePicker(inputs))
	}
}

func TestDockUsageResetCoverage(t *testing.T) {
	recent := incident.TierPruned{Count: 1, NewestAt: usageTime(usageAt(24))}
	for _, tc := range []struct {
		name    string
		pruned  incident.Pruned
		partial bool
	}{
		{"reset may be missing", incident.Pruned{Key: recent}, true},
		{"legacy drops", incident.Pruned{}, true},
		{"only routine checks missing", incident.Pruned{Routine: recent}, false},
		{"only conditions missing", incident.Pruned{Condition: recent}, false},
		{"only activity missing", incident.Pruned{Activity: recent}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reset := incident.ControlChange{Operation: sessionResetByThread, SaveObservedAt: usageAt(1)}
			journal := incident.Journal{
				SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: tc.pruned,
				Records: []incident.Record{{Kind: "control", CheckStartedAt: reset.SaveObservedAt, ControlChange: &reset}},
			}
			st := &statusOut{Savings: describeSavings(&journal, savingsSpaced{}, nil, nil, contextStatus{}, dockNow)}
			inputs := []dockUsageInput{{Status: st}}
			total := dockUsageTotals(inputs)
			if dockUsagePicker(inputs) != "No withheld wakes in the available history this week" || !strings.HasPrefix(total[0], "Across 1 loop this week: 0 silent checks recorded, 0 withheld wakes recorded, 0 messages of a recognized type and ") {
				t.Errorf("partial zeros %q, picker %q", total, dockUsagePicker(inputs))
			}
			line := dockUsageResets(st.Savings)
			prefix, suffix := "1 session reset:", "and 1 session reset."
			if tc.partial {
				prefix, suffix = "At least 1 session reset:", "and at least 1 session reset."
			}
			if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(total[0], suffix) {
				t.Errorf("reset %q, totals %q", line, total)
			}
		})
	}
}

func TestDockUsageUnknownResets(t *testing.T) {
	from := dockNow.Truncate(24*time.Hour).AddDate(0, 0, 1-savingsDays)
	before := from.Add(-time.Nanosecond)
	keyLoss := func(at *time.Time) incident.Journal {
		return incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: incident.Pruned{Key: incident.TierPruned{Count: 1, NewestAt: at}}}
	}
	unknown := incident.Record{Kind: "control", CheckStartedAt: before, ControlChange: &incident.ControlChange{Operation: "unavailable", SaveObservedAt: from}}
	for _, tc := range []struct {
		name    string
		journal incident.Journal
	}{
		{"before controls", incident.Journal{SchemaVersion: 3}},
		{"unknown time", keyLoss(nil)},
		{"start before possible save", keyLoss(&before)},
		{"unavailable operation", incident.Journal{SchemaVersion: incident.SchemaVersion, Records: []incident.Record{unknown}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &statusOut{Savings: describeSavings(&tc.journal, savingsSpaced{}, nil, nil, contextStatus{}, dockNow)}
			inputs := []dockUsageInput{{Status: st}}
			if got := dockUsageTotals(inputs); !strings.HasSuffix(got[0], "0 session resets recorded.") || dockUsageResets(st.Savings) != "No session resets appear in the available history this week." {
				t.Error(got)
			}
		})
	}
}

func TestDockUsageOutsideResetPeriod(t *testing.T) {
	from := dockNow.Truncate(24*time.Hour).AddDate(0, 0, 1-savingsDays)
	for _, at := range []time.Time{from.Add(-time.Nanosecond), dockNow.Add(time.Nanosecond)} {
		unknown := incident.Record{Kind: "control", CheckStartedAt: at, ControlChange: &incident.ControlChange{Operation: "unavailable", SaveObservedAt: at}}
		journal := incident.Journal{SchemaVersion: incident.SchemaVersion, Records: []incident.Record{unknown}}
		st := &statusOut{Savings: describeSavings(&journal, savingsSpaced{}, nil, nil, contextStatus{}, dockNow)}
		total := dockUsageTotals([]dockUsageInput{{Status: st}})
		if len(total) != 1 || !strings.HasSuffix(total[0], "and 0 session resets.") || dockUsageResets(st.Savings) != "No session resets this week." {
			t.Errorf("unavailable operation outside the week at %v affected resets: %q", at, total)
		}
	}
}

func TestDockUsageDeviceCountLimits(t *testing.T) {
	at := usageAt(24)
	journal := incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, Pruned: incident.Pruned{Condition: incident.TierPruned{Count: 1, NewestAt: &at}}, Records: []incident.Record{savingsTick(usageAt(2), "wake", "idle"), savingsTick(usageAt(1), "none", "idle")}}
	makeLoop := func(n int) *statusOut {
		day := state.ActivityRollupDay{Day: at.Format(time.DateOnly), Sends: map[string]int{"wake": n}, ChecksSentNothing: map[string]int{"idle": n}, WithheldWakes: map[string]int{"idle": n}}
		r := &state.ActivityRollup{Since: usageAt(168), LastAt: usageAt(1), Days: []state.ActivityRollupDay{day}}
		return &statusOut{Savings: describeSavings(&journal, savingsSpaced{}, r, nil, contextStatus{}, dockNow)}
	}
	inputs := []dockUsageInput{{Status: makeLoop(math.MaxInt - 2)}, {Status: makeLoop(0)}}
	maximum := groupDigits(math.MaxInt)
	if got := dockUsageTotals(inputs); strings.Count(got[0], "at least "+maximum) != 3 || dockUsagePicker(inputs) != "At least "+maximum+" wakes withheld this week" {
		t.Fatalf("exact limit %q, picker %q", got, dockUsagePicker(inputs))
	}
	inputs[0].Status = makeLoop(math.MaxInt - 1)
	for _, i := range []int{0, 1} {
		got := dockUsageTotals(inputs)
		if got[0] != "Across 2 loops this week: silent check count unavailable, withheld wake count unavailable, message count unavailable and 0 session resets." || dockUsagePicker(inputs) != "Withheld wake count unavailable" {
			t.Errorf("overflow order %d %q, picker %q", i, got, dockUsagePicker(inputs))
		}
		slices.Reverse(inputs)
	}
	*inputs[0].Status.Savings.Sends.Total = 0
	if got := dockUsageTotals(inputs); !strings.Contains(got[0], "at least 1 message sent and 0 session resets.") {
		t.Fatalf("other totals lost %q", got)
	}
}
