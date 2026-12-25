package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func recordEmptyUsageJournal(t *testing.T, dir string) {
	t.Helper()
	j, err := incident.Load(dir)
	if err != nil || j.NextSequence != 1 || len(j.Records) != 0 {
		t.Fatalf("expected initial journal, got %v, %v", j, err)
	}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, incident.FileName), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceTotalsMixedEvidence(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	const (
		unread      = "This loop's check history could not be read, so what looptender did this week cannot be counted."
		noReading   = "No context window reading has been recorded for this thread yet."
		unsupported = "This loop's agent reports no context window size, so there is no context reading for it."
		noSends     = "No messages were sent this week, so looptender added no turns."
		oneWake     = "1 message sent: 1 wake. It is a turn looptender added to the conversation."
		noWithheld  = "No wakes were withheld this week."
	)
	unavailable := studioLoopUsage{Silent: "Unavailable", Withheld: "Unavailable", Sent: "Unavailable", History: "Check history unavailable."}
	cases := []struct {
		history, key, file, picker, contextLine, sends string
		studio                                         studioLoopUsage
	}{
		{"absent", fx.bbOwnKey, fx.bbOwnCfg, "Nothing recorded", noReading, "", unavailable},
		{"empty", fx.headlessStdKey, fx.headlessStdCfg, "Nothing withheld this week", unsupported, noSends, studioLoopUsage{Silent: "0", Withheld: "0", Sent: "0"}},
		{"wake", fx.headlessOwnKey, fx.headlessOwnCfg, "Nothing withheld this week", unsupported, oneWake, studioLoopUsage{Silent: "0", Withheld: "0", Sent: "1"}},
		{"corrupt", fx.headlessCodexKey, fx.headlessCodexCfg, "Nothing recorded", unsupported, "", unavailable},
	}
	configs := make(map[string]*config.Config)
	for _, tc := range cases {
		cfg, err := config.Load(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		configs[tc.key] = cfg
		dir := cfg.Loop.StateDir
		path := filepath.Join(dir, incident.FileName)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected fixture history")
		}
		switch tc.history {
		case "absent":
			continue
		case "empty":
			recordEmptyUsageJournal(t, dir)
		case "wake":
			appendTimelineRecord(t, dir, savingsTick(fx.now.Add(-time.Hour), "wake", "idle"))
		case "corrupt":
			if err = os.WriteFile(path, []byte("broken"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	before := snapshotTree(t, fx.root)
	defer func() {
		if snapshotTree(t, fx.root) != before {
			t.Error("usage reads changed the fixture")
		}
	}()
	get := func(read func(string, string, string, func(*http.Request)) *httptest.ResponseRecorder, path string, out any) {
		t.Helper()
		r := read(http.MethodGet, path, "", nil)
		if r.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, r.Code)
		}
		if err := json.Unmarshal(r.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	var page dockUsagePage
	get(fx.w.dockPage, dockUsagePath, &page)
	if !page.ReadOnly || !page.Complete || len(page.Loops) != len(cases) {
		t.Fatalf("usage readOnly=%t complete=%t loops=%d", page.ReadOnly, page.Complete, len(page.Loops))
	}
	wantTotal := []string{
		"Across 2 loops this week: 0 checks sent nothing, 0 wakes withheld, 1 message sent and 0 session resets.",
		"2 loops' histories could not be read and are not counted.",
	}
	if !slices.Equal(page.Total, wantTotal) {
		t.Errorf("device totals = %q, want %q", page.Total, wantTotal)
	}
	var activity studioDeviceActivity
	get(fx.w.request, studioActivityPath, &activity)
	if activity.Registered != len(cases) || activity.Counted != 2 || activity.Counts == nil || *activity.Counts != (studioActivityCounts{Sent: 1}) {
		t.Errorf("Studio read %d of %d, totals %+v", activity.Counted, activity.Registered, activity.Counts)
	}
	var report dockReport
	get(fx.w.dockPage, dockAPIPath, &report)
	if !report.ReadOnly || !report.Complete || report.UsagePicker != "Nothing withheld this week" {
		t.Errorf("dock readOnly=%t complete=%t picker=%q", report.ReadOnly, report.Complete, report.UsagePicker)
	}
	byKey := make(map[string]dockUsageLoop)
	for _, loop := range page.Loops {
		byKey[loop.Key] = loop
	}
	for _, tc := range cases {
		t.Run(tc.history, func(t *testing.T) {
			loop, ok := byKey[tc.key]
			if !ok {
				t.Fatalf("missing usage for %q", tc.key)
			}
			cfg := configs[tc.key]
			st, err := readStatusWithOptions(context.Background(), cfg, fx.now, defaultStaleAfter, noDaemon, statusReadOptions{skipDelivery: true})
			if err != nil {
				t.Fatal(err)
			}
			if got := dockUsagePicker([]dockUsageInput{{Key: tc.key, Status: &st}}); got != tc.picker {
				t.Errorf("picker = %q, want %q", got, tc.picker)
			}
			u := studioLoopUsageOf(cfg, fx.now)
			got := studioLoopUsage{Silent: u.Silent, Withheld: u.Withheld, Sent: u.Sent, History: u.History}
			if !reflect.DeepEqual(got, tc.studio) {
				t.Errorf("Studio counts and history = %+v, want %+v", got, tc.studio)
			}
			brief := []string{unread, tc.contextLine}
			did := []string{unread}
			window := []string{tc.contextLine}
			if tc.history == "absent" {
				const missing = "No check history is recorded for this loop. Weekly activity counts are unavailable."
				brief[0], did[0] = missing, missing
				did = append(did, "Spaced wakes: unavailable; this loop's records hold no count of spaced wakes.", dockUsageEstimate(savingsStatus{}))
			}
			if tc.sends != "" {
				estimate := dockUsageEstimate(savingsStatus{})
				brief = []string{noWithheld, tc.sends, estimate, tc.contextLine}
				did = []string{"0 checks sent nothing this week.", noWithheld, tc.sends, "Spaced wakes: unavailable; this loop's records hold no count of spaced wakes.", estimate}
				window = append(window, "No session resets this week.")
			}
			if !slices.Equal(loop.Brief, brief) {
				t.Errorf("Brief = %q, want %q", loop.Brief, brief)
			}
			if !slices.Equal(loop.Did, did) {
				t.Errorf("Did = %q, want %q", loop.Did, did)
			}
			if !slices.Equal(loop.Window, window) {
				t.Errorf("Window = %q, want %q", loop.Window, window)
			}
		})
	}
}

func TestDeviceTotalsIncompleteInventory(t *testing.T) {
	in := dockEvidence{}.input()
	in.Status = usageStatus()
	report := buildDockReport([]dockInput{in}, dockNow, time.Minute, defaultStaleAfter, false, true, 1, false)
	page := report.usage
	if report.Complete || page.Complete || !page.ReadOnly || report.Registry.Count != 2 || report.Registry.Omitted != 1 || len(page.Loops) != 1 {
		t.Fatalf("report complete=%t usage complete=%t readOnly=%t registry=%+v loops=%d", report.Complete, page.Complete, page.ReadOnly, report.Registry, len(page.Loops))
	}
	want := []string{"Across 1 loop this week: 0 checks sent nothing, 0 wakes withheld, 0 messages sent and 0 session resets."}
	if !slices.Equal(page.Total, want) || report.UsagePicker != "Nothing withheld this week" {
		t.Errorf("totals = %q, picker = %q", page.Total, report.UsagePicker)
	}
}

func TestDeviceMissingHistoryKeepsIndependentRecords(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	cfg, err := config.Load(fx.bbOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := cfg.Loop.StateDir
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.NoteContext(st.Target(), state.ContextReading{At: fx.now, UsedTokens: 12000, WindowTokens: 200000})
	st.CountIdleSpaced("idle_unchanged", fx.now)
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	read := func() statusOut {
		t.Helper()
		before := snapshotTree(t, fx.root)
		out, err := readStatusWithOptions(context.Background(), cfg, fx.now, defaultStaleAfter, noDaemon, statusReadOptions{skipDelivery: true})
		if err != nil {
			t.Fatal(err)
		}
		if before != snapshotTree(t, fx.root) {
			t.Fatal("status read changed evidence")
		}
		return out
	}
	absent := read()
	checkIndependent := func(status statusOut, explanation string) {
		t.Helper()
		loop := dockUsageLoopOf(dockUsageInput{Status: &status})
		if len(loop.Days) != 1 || loop.Days[0].Last != "12,000" || !strings.Contains(strings.Join(loop.Window, " "), "12,000") || strings.Contains(strings.Join(loop.Window, " "), "No session resets") {
			t.Errorf("context = %+v, window = %q", loop.Days, loop.Window)
		}
		if !slices.Contains(loop.Did, dockUsageSpaced(status.Savings.SpacedWakes)) || !strings.Contains(strings.Join(loop.Did, " "), "1 wake spaced") || !slices.Contains(loop.Did, dockUsageEstimate(status.Savings)) {
			t.Errorf("activity = %q", loop.Did)
		}
		if got := dockUsageTotals([]dockUsageInput{{Status: &status}}); !slices.Equal(got, []string{"No loop's check history could be read, so nothing can be counted this week."}) {
			t.Errorf("unavailable totals = %q", got)
		}
		if len(loop.Did) == 0 || loop.Did[0] != explanation {
			t.Errorf("activity = %q, want %q", loop.Did, explanation)
		}
	}
	checkIndependent(absent, "No check history is recorded for this loop. Weekly activity counts are unavailable.")
	recordEmptyUsageJournal(t, dir)
	recorded := read()
	if !slices.Contains(dockUsageLoopOf(dockUsageInput{Status: &recorded}).Window, "No session resets this week.") {
		t.Error("lost recorded zero resets")
	}
	if absent.Savings.Sends.Reason != "record_missing" || absent.Savings.History.Reason != "record_missing" {
		t.Errorf("missing history sends = %+v, history = %+v", absent.Savings.Sends, absent.Savings.History)
	}
	if recorded.Savings.Sends.Reason == "record_missing" || recorded.Savings.History.Reason == "record_missing" {
		t.Errorf("recorded history sends = %+v, history = %+v", recorded.Savings.Sends, recorded.Savings.History)
	}
	if !reflect.DeepEqual(absent.Savings.SpacedWakes, recorded.Savings.SpacedWakes) || !reflect.DeepEqual(absent.NoProgress, recorded.NoProgress) {
		t.Error("missing history changed independent records")
	}
	if err := os.WriteFile(filepath.Join(dir, incident.FileName), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	checkIndependent(read(), "This loop's check history could not be read, so what looptender did this week cannot be counted.")
}
