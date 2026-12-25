//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func TestClassicUsageDetailsOutsideClassic(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	fx.w.h.changes = nil
	cfg, err := config.Load(fx.bbOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := cfg.Loop.StateDir
	at := func(minutes int) time.Time { return fx.now.Add(-time.Duration(minutes) * time.Minute) }

	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.NoteContext(st.Target(), state.ContextReading{At: at(26 * 60), UsedTokens: 150000, WindowTokens: 200000})
	st.NoteContext(st.Target(), state.ContextReading{At: at(120), UsedTokens: 12000, WindowTokens: 200000, Estimated: true})
	st.NoteContext(st.Target(), state.ContextReading{At: at(5), UsedTokens: 48000, WindowTokens: 200000})
	st.IdleSpacedDays = []state.IdleSpacedDay{
		{Day: "2026-12-01", Counts: map[string]int{"idle_unchanged": 90}},
		{Day: "2026-12-17", Counts: map[string]int{"idle_unchanged": 4}},
		{Day: "2026-12-18", Counts: map[string]int{"idle_unchanged": 3}},
	}
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}

	minute := 100
	record := func(r incident.Record) {
		r.CheckStartedAt = at(minute)
		if r.ControlChange != nil {
			r.ControlChange.SaveObservedAt = r.CheckStartedAt
		}
		appendTimelineRecord(t, dir, r)
		minute--
	}
	for _, reason := range []string{"idle_unchanged", "child_busy", "idle", "child_input", "child_error", "child_unverified", "network_down", "idle_unchanged"} {
		record(savingsTick(fx.now, "none", reason))
	}
	record(savingsSeen(savingsTick(fx.now, "none", "limit_wait"), "limited"))
	wake := savingsTick(fx.now, "wake", "idle")
	wake.ContextBytes = 460
	record(wake)
	for _, operation := range []string{sessionResetByThread, sessionResetByTerminal} {
		record(incident.Record{
			Kind: "control", ControlChange: &incident.ControlChange{Operation: operation},
			ControlBefore: &incident.Controls{Enabled: true}, ControlAfter: &incident.Controls{Enabled: true},
		})
	}
	journal, err := incident.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	pruned := at(30 * 60)
	journal.Dropped = 1
	journal.NextSequence++
	journal.Pruned.Key = incident.TierPruned{Count: 1, NewestAt: &pruned}
	raw, err := json.Marshal(journal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, incident.FileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	export := usageFixture()
	export.Loop = cfg.Loop.Name
	if raw, err = json.Marshal(export); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "usage-evidence.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	other, err := config.Load(fx.headlessStdCfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"none", "wake", "wake"} {
		r := savingsTick(at(minute), action, "idle")
		appendTimelineRecord(t, other.Loop.StateDir, r)
		minute--
	}

	did, studio, status := readActivityParity(t, fx)
	var page dockUsagePage
	if r := fx.w.dockPage("GET", dockUsagePath, "", nil); r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &page) != nil {
		t.Fatal("classic Usage unavailable")
	}
	i := slices.IndexFunc(page.Loops, func(l dockUsageLoop) bool { return l.Key == fx.bbOwnKey })
	if i < 0 {
		t.Fatal("classic Usage lost the loop")
	}
	classic := page.Loops[i]
	window := strings.Join(classic.Window, " ")
	code, text, errs := setupCommand(t, "status", "-c", fx.bbOwnCfg, "--now", fx.now.Format(time.RFC3339))
	if code != 0 {
		t.Fatalf("status exited %d: %s", code, errs)
	}
	var device studioDeviceActivity
	if r := fx.w.request("GET", studioActivityPath, "", nil); r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &device) != nil || device.Counts == nil {
		t.Fatal("Studio device activity unavailable")
	}
	contains := func(where, text string, phrases ...string) {
		t.Helper()
		for _, phrase := range phrases {
			if !strings.Contains(text, phrase) {
				t.Errorf("%s missing %q in:\n%s", where, phrase, text)
			}
		}
	}

	t.Run("device totals", func(t *testing.T) {
		contains("classic", strings.Join(page.Total, " "),
			"Across 2 loops this week: at least 10 checks sent nothing, at least 9 wakes withheld, at least 3 messages sent and at least 2 session resets.",
			"2 loops' histories could not be read and are not counted.")
		want := studioActivityCounts{Silent: 10, Withheld: 9, Sent: 3, Resets: 2, ActivityPartial: true, ResetsPartial: true}
		if device.Registered != 4 || device.Counted != 2 || *device.Counts != want {
			t.Errorf("Studio device activity: %+v, counts %+v", device, *device.Counts)
		}
	})
	t.Run("spaced wakes", func(t *testing.T) {
		contains("classic", did, "7 wakes spaced: ")
		contains("status", text, "  spaced wakes: 7 checks (")
		if n := status.Savings.SpacedWakes.Total; n == nil || *n != 7 {
			t.Errorf("status --json: %+v", status.Savings.SpacedWakes)
		}
	})
	t.Run("individual resets", func(t *testing.T) {
		contains("classic", window, "At least 2 session resets: Fri 18 Dec 10:30 UTC, run in the thread, 12,000 tokens before and 48,000 after; Fri 18 Dec 10:31 UTC, run from a terminal, 12,000 tokens before and 48,000 after.")
		contains("status", text, "  session resets: at least 2 resets: 2026-12-18T10:30:00Z by thread, before 12,000 tokens, after 48,000 tokens; 2026-12-18T10:31:00Z by terminal, before 12,000 tokens, after 48,000 tokens\n")
		if r := status.Savings.Resets; !r.Partial || len(r.Items) != 2 {
			t.Errorf("status --json: %+v", r)
		}
	})
	t.Run("measurement export", func(t *testing.T) {
		m := classic.Measurement
		if m.Availability != "recorded" || len(m.Trend) != 2 || len(m.Estimate) < 3 {
			t.Fatalf("classic: %+v", m)
		}
		contains("status", text, "usage measurement: "+m.Details[0]+"\n", "  "+m.Avoided+"\n")
		for _, line := range slices.Concat(m.Details[1:], m.Trend, m.Estimate) {
			contains("status", text, "\n  "+line+"\n")
		}
		if !slices.Equal(status.UsageMeasurement.Estimate, m.Estimate) || !slices.Equal(status.UsageMeasurement.Trend, m.Trend) {
			t.Errorf("status --json: %+v", status.UsageMeasurement)
		}
	})
	t.Run("grouped and partial breakdown", func(t *testing.T) {
		contains("classic", did, "At least 9 checks sent nothing: 2 because", "At least 8 wakes withheld: 2 because", "1 for other reasons", "older records were pruned")
		contains("status", text, "checks that sent nothing: at least 9 checks (", "withheld wakes: at least 8 checks (", "1 limit_wait", "history: incomplete for the period (history_pruned)")
		if studio.Silent != "At least 9" || studio.Withheld != "At least 8" || studio.Sent != "At least 1" || studio.Breakdown == nil || studio.History == "" {
			t.Fatalf("Studio: %+v", studio)
		}
		rows := studio.Breakdown.Withheld
		if len(rows) != 7 || rows[0] != (studioUsageRow{"idle_unchanged", "2"}) || rows[6] != (studioUsageRow{"other", "1"}) {
			t.Errorf("Studio rows: %+v", rows)
		}
	})
	t.Run("supervision context", func(t *testing.T) {
		contains("classic", did, "1 check's messages carried the supervision context, 460 bytes in all.")
		s := status.Savings.Sends
		if s.ContextBlocks == nil || *s.ContextBlocks != 1 || s.ContextBytes == nil || *s.ContextBytes != 460 {
			t.Errorf("status --json: %+v", s)
		}
	})
	t.Run("context readings", func(t *testing.T) {
		contains("classic", window, "lowest reading was 12,000 tokens and the highest 150,000 tokens", "The last 3 readings, oldest first: 150,000, 12,000, 48,000 tokens.")
		if !slices.Equal(classic.Days, studio.Days) || len(studio.Days) != 2 || !studio.Days[1].Estimated {
			t.Errorf("classic days %+v, Studio days %+v", classic.Days, studio.Days)
		}
		contains("status", text, "2026-12-17 lowest 150,000, highest 150,000, last 150,000 (1 reading)", "2026-12-18 lowest 12,000, highest 48,000, last 48,000 (2 readings)")
		e, recent := status.Savings.Estimate, status.ContextWindow.Recent
		if e.LowestReading == nil || *e.LowestReading != 12000 || e.HighestReading == nil || *e.HighestReading != 150000 || len(recent) != 3 || recent[0].UsedTokens != 150000 || recent[2].UsedTokens != 48000 {
			t.Errorf("status --json: %+v, recent %+v", e, recent)
		}
	})
}

func TestStatusSaysResetHistoryIsPartial(t *testing.T) {
	legacy := incident.Journal{SchemaVersion: 3}
	complete := incident.Journal{SchemaVersion: incident.SchemaVersion}
	for _, tc := range []struct {
		name    string
		journal *incident.Journal
		partial bool
		text    string
	}{
		{"complete", &complete, false, "none in the period"},
		{"without control details", &legacy, true, "none in the available history; some reset records may be missing"},
		{"unreadable", nil, false, "unavailable; incidents.json could not be read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := describeSavings(tc.journal, savingsSpaced{}, nil, nil, contextStatus{}, savingsNow).Resets
			if got.Partial != tc.partial || got.Text != tc.text {
				t.Errorf("resets %+v", got)
			}
		})
	}
}

func TestStatusPrintsOnlyASuppliedMeasurement(t *testing.T) {
	dir := t.TempDir()
	now := usageFixture().To
	print := func() string {
		var out strings.Builder
		printUsageMeasurement(&out, loadUsageEvidence(dir, "example", now))
		return out.String()
	}
	if got := print(); got != "" {
		t.Errorf("without an export: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "usage-evidence.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := print(), "usage measurement: Usage evidence unavailable; invalid, conflicting or unsupported export.\n"; got != want {
		t.Errorf("invalid export: %q", got)
	}
}
