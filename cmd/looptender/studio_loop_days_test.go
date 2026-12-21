package main

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/test/contract"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestStudioLoopUsageFullWindow(t *testing.T) {
	cfg := studioUsageFixture(t)
	var st state.File
	for i := state.ContextDaysKept - 1; i >= 0; i-- {
		st.NoteContext(st.Target(), state.ContextReading{At: dockNow.AddDate(0, 0, -i), UsedTokens: math.MaxInt64, WindowTokens: math.MaxInt64, Estimated: true})
	}
	if err := state.Save(cfg.Loop.StateDir, st); err != nil {
		t.Fatal(err)
	}
	usage := studioLoopUsageOf(cfg, dockNow)
	if !strings.Contains(usage.Context, "(100%)") {
		t.Fatalf("full context window: %s", usage.Context)
	}

	if len(usage.Days) != 7 || usage.Days[6].Last != "9,223,372,036,854,775,807" {
		t.Fatalf("truncated readings: %+v", usage.Days)
	}
	capture := studioLoopPRCapture{
		FinishedAt: dockNow.Format(time.RFC3339), Freshness: "fresh", Head: "aaaaaaaaaaaa",
		Checks: strings.Repeat("x", 256), Reviews: strings.Repeat("y", 256),
	}
	doc := studioLoopDiagnostics{
		SchemaVersion: 2, Loop: "l000000000001", ReadAt: dockNow.Format(time.RFC3339), Usage: usage,
		PR: studioLoopPR{State: "cached", Repo: strings.Repeat("a", 100) + "/" + strings.Repeat("b", 100), Number: "9223372036854775807",
			Latest: &capture, Historical: []studioLoopPRCapture{capture}},
	}
	raw, err := dockPRDeliveryJSON(doc, 16<<10, true)
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "loopDiagnostics", raw)
}

func TestStudioLoopUsageDailyEligibility(t *testing.T) {
	cfg := studioUsageFixture(t)
	var st state.File
	st.NoteContext(st.Target(), state.ContextReading{At: usageAt(24 * 7), UsedTokens: 1, WindowTokens: 3})
	read := func() studioLoopUsage {
		t.Helper()
		if err := state.Save(cfg.Loop.StateDir, st); err != nil {
			t.Fatal(err)
		}
		return studioLoopUsageOf(cfg, dockNow)
	}
	if u := read(); len(u.Days) != 0 || !strings.Contains(u.Context, "(33%)") {
		t.Fatalf("latest reading outside this week: %+v", u)
	}
	st.NoteContext(st.Target(), state.ContextReading{At: usageAt(1), UsedTokens: 0, WindowTokens: 3})
	if u := read(); len(u.Days) != 1 || u.Days[0].Last != "0" {
		t.Fatalf("missing recorded zero: %+v", u)
	}
	latest := st.Context.Latest
	for _, r := range []state.ContextReading{
		{WindowTokens: 3},
		{At: latest.At, UsedTokens: -1, WindowTokens: 3},
		{At: latest.At, WindowTokens: 0},
	} {
		st.Context.Latest = r
		if u := read(); len(u.Days) != 0 || u.Context != "Unavailable" {
			t.Fatalf("invalid latest exposed context: %+v", u)
		}
	}
	st.Context.Latest = latest
	cfg.Loop.Agent.BB = nil
	if u := read(); len(u.Days) != 0 || u.Context != "Unavailable" {
		t.Fatalf("non-BB target exposed context: %+v", u)
	}
}

func TestStudioLoopDiagnosticsDailyParity(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	w := fx.w
	w.h.changes = nil
	cfg, err := config.Load(fx.bbOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	var st state.File
	for _, r := range []state.ContextReading{
		{At: fx.now.Add(-7 * 24 * time.Hour), UsedTokens: 700, WindowTokens: 200000},
		{At: fx.now.Add(-6 * 24 * time.Hour), UsedTokens: 150000, WindowTokens: 200000, Estimated: true},
		{At: fx.now.Add(-6*24*time.Hour + time.Hour), UsedTokens: 0, WindowTokens: 100000},
		{At: fx.now.Add(-4 * time.Hour), UsedTokens: 12000, WindowTokens: 200000},
		{At: fx.now.Add(-time.Hour), UsedTokens: 48000, WindowTokens: 200000},
	} {
		st.NoteContext(st.Target(), r)
	}
	if err = state.Save(cfg.Loop.StateDir, st); err != nil {
		t.Fatal(err)
	}
	appendTimelineRecord(t, cfg.Loop.StateDir, savingsTick(fx.now.Add(-time.Hour), "wake", "idle"))
	before := snapshotTree(t, fx.root)
	a := w.request("GET", dockUsagePath, "", nil)
	var page dockUsagePage
	if a.Code != 200 || json.Unmarshal(a.Body.Bytes(), &page) != nil {
		t.Fatal("classic unavailable")
	}
	var days []dockUsageDay
	for _, l := range page.Loops {
		if l.Key == fx.bbOwnKey {
			days = l.Days
		}
	}
	if len(days) != 2 || !days[0].Estimated || days[0].Highest != "150,000" || days[0].Last != "0" || days[1].Last != "48,000" {
		t.Fatalf("unexpected classic days %+v", days)
	}
	b := w.request("GET", studioWorkPrefix+fx.bbOwnKey+"/diagnostics?identifiers=1", "", nil)
	var selected studioLoopDiagnostics
	if b.Code != 200 || json.Unmarshal(b.Body.Bytes(), &selected) != nil || !strings.Contains(selected.Usage.Context, "48,000") {
		t.Fatalf("unexpected Studio result %d %+v", b.Code, selected)
	}
	if before != snapshotTree(t, fx.root) {
		t.Fatal("read modified fixture")
	}
	studioValidateServed(t, "loopDiagnostics", b.Body.Bytes())
	if !strings.Contains(b.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("cacheable daily readings")
	}
	for _, path := range []string{studioSnapshotPath, studioSnapshotPath + "?identifiers=1"} {
		snap := w.request("GET", path, "", nil)
		if snap.Code != 200 || strings.Contains(snap.Body.String(), "150,000") || strings.Contains(snap.Body.String(), "150000") {
			t.Fatalf("unexpected snapshot status or daily data for %s: %d", path, snap.Code)
		}
	}
	if !slices.Equal(days, selected.Usage.Days) {
		t.Fatalf("daily mismatch: classic %+v, Studio %+v", days, selected.Usage)
	}
}

func TestStudioLoopUsageDailySelection(t *testing.T) {
	from := time.Date(2028, 2, 24, 0, 0, 0, 0, time.UTC)
	var days []state.ContextDay
	for n := 9; n >= -21; n-- {
		days = append(days, state.ContextDay{Day: from.AddDate(0, 0, n).Format(time.DateOnly), Count: 2, Lowest: 0, Highest: 150000, Last: 0, WindowTokens: 100000, Estimated: true})
	}
	got := studioContextDays(days, from)
	if len(got) != 7 || got[0].Day != "Thu 24 Feb" || got[6].Day != "Wed 1 Mar" || !got[5].Estimated || got[5].Highest != "150,000" || got[5].Window != "100,000" {
		t.Fatalf("range %#v", got)
	}
	want := slices.Delete(slices.Clone(got), 4, 5)
	for i, bad := range []func(*state.ContextDay){
		func(d *state.ContextDay) { d.Day = "private-example" },
		func(d *state.ContextDay) { d.Count = 0 },
		func(d *state.ContextDay) { d.Last = 150001 },
		func(d *state.ContextDay) { d.Lowest = -1 },
		func(d *state.ContextDay) { d.Lowest = 1 },
		func(d *state.ContextDay) { d.WindowTokens = 0 },
	} {
		input := slices.Clone(days)
		bad(&input[5])
		if rows := studioContextDays(input, from); !slices.Equal(rows, want) {
			t.Fatalf("invalid row case %d did not drop cleanly: %+v", i, rows)
		}
	}
	dup := append(slices.Clone(days), days[5], days[5])
	if rows := studioContextDays(dup, from); !slices.Equal(rows, want) {
		t.Fatalf("duplicates %+v", rows)
	}
}

func TestStudioLoopDiagnosticsDailyContract(t *testing.T) {
	s, err := contract.Load()
	if err != nil {
		t.Fatal(err)
	}
	row := dockUsageDay{Day: "Thu 24 Feb", Lowest: "0", Highest: "150,000", Last: "0", Window: "100,000", Estimated: true}
	doc := studioLoopDiagnostics{
		SchemaVersion: 2, Loop: "l000000000001", ReadAt: "2028-02-24T02:03:04Z",
		Usage: studioLoopUsage{Period: "7 days", Silent: "0", Withheld: "0", Sent: "0", Context: "0 of 100,000 tokens", Days: []dockUsageDay{row}},
		PR:    studioLoopPR{State: "not_recorded", Historical: []studioLoopPRCapture{}},
	}
	check := func(valid bool) {
		t.Helper()
		raw, e := json.Marshal(doc)
		if e != nil {
			t.Fatal(e)
		}
		if err := s.Validate("loopDiagnostics", raw); (err == nil) != valid {
			t.Fatalf("want valid %t: %v", valid, err)
		}
	}
	check(true)
	doc.Usage.Days[0].Window = "0"
	check(false)
	doc.Usage.Days = []dockUsageDay{row, row, row, row, row, row, row, row}
	check(false)
	doc.Usage.Days = nil
	check(true)
}
