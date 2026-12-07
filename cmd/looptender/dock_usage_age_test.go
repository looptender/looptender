package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func TestDockMarksOldUsageReadingsApartFromEndedWindows(t *testing.T) {
	type reading struct {
		loop    string
		age     time.Duration
		resetIn time.Duration
	}
	build := func(staleAfter time.Duration, readings ...reading) dockReport {
		var inputs []dockInput
		for n, x := range readings {
			in := dockEvidence{controls: &clientControls{Enabled: true}}.input()
			in.Entry = registry.Entry{ID: fmt.Sprintf("loop_%032x", n+1), Loop: x.loop}
			c := config.Candidate{ID: state.Primary}
			c.Adapter, c.Provider, c.Group = "bb", "example", "group-"+x.loop
			in.Chain = &dockChainInput{Primary: c}
			read, reset := dockNow.Add(-x.age), dockNow.Add(x.resetIn)
			w := usageWindowView{UsageWindow: probe.UsageWindow{Key: "seven_day", Used: 0.4, ResetsAt: &reset}, Stale: !reset.After(dockNow)}
			st := "available"
			if w.Stale {
				st = "stale"
			}
			in.Chain.PrimaryUse = &usageView{State: st, ObservedAt: &read, AgeSeconds: secondsSince(dockNow, read), Windows: []usageWindowView{w}, ProbesOnly: true}
			inputs = append(inputs, in)
		}
		return buildDockReport(inputs, dockNow, time.Minute, staleAfter, false, true, 0, true)
	}
	usage := func(r dockReport, loop string) dockUsageTarget {
		t.Helper()
		l := dockLoopNamed(t, r, loop)
		u := l.Chain.Entries[0].Usage
		for _, x := range r.Routes {
			if x.Key == l.Chain.Entries[0].Route && (x.Usage.Old != u.Old || x.Usage.Availability != u.Availability) {
				t.Errorf("%s: route usage %+v, loop usage %+v", loop, x.Usage, u)
			}
		}
		return u
	}

	r := build(defaultStaleAfter,
		reading{"example-fresh", 10 * time.Minute, 48 * time.Hour},
		reading{"example-old", 27 * time.Hour, 48 * time.Hour},
		reading{"example-ended", 10 * time.Minute, -5 * time.Minute},
	)
	if u := usage(r, "example-fresh"); u.Availability != "available" || u.Old {
		t.Errorf("fresh reading: %+v", u)
	}
	if u := usage(r, "example-old"); u.Availability != "available" || !u.Old || u.Windows[0].Stale {
		t.Errorf("old reading: %+v", u)
	}
	if u := usage(r, "example-ended"); u.Availability != "stale" || u.Old || !u.Windows[0].Stale {
		t.Errorf("ended reading: %+v", u)
	}
	if r.OldestUsageAgeSeconds == nil || *r.OldestUsageAgeSeconds != int64(27*time.Hour/time.Second) {
		t.Errorf("oldest usage age %v", r.OldestUsageAgeSeconds)
	}

	if u := usage(build(5*time.Minute, reading{"example-fresh", 10 * time.Minute, 48 * time.Hour}), "example-fresh"); !u.Old {
		t.Errorf("10 min reading with a 5 min stale-after: %+v", u)
	}
	if u := usage(build(time.Hour, reading{"example-edge", time.Hour, 48 * time.Hour}), "example-edge"); u.Old {
		t.Errorf("reading at stale-after: %+v", u)
	}

	fresh := build(defaultStaleAfter, reading{"example-fresh", 10 * time.Minute, 48 * time.Hour})
	if fresh.OldestUsageAgeSeconds != nil {
		t.Errorf("oldest usage age %d with no old reading", *fresh.OldestUsageAgeSeconds)
	}
	body, err := json.Marshal(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(body); strings.Contains(s, `"oldestUsageAgeSeconds"`) || strings.Contains(s, `"old":`) {
		t.Errorf("absent fields serialized: %s", s)
	}
	body, err = json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(body); !strings.Contains(s, `"oldestUsageAgeSeconds":97200`) || !strings.Contains(s, `"old":true`) {
		t.Errorf("old reading not in the data")
	}
}

func TestDockOldUsageNeedsPersonOnlyNearLimit(t *testing.T) {
	age := func(d time.Duration) *int64 { s := int64(d / time.Second); return &s }
	win := func(pct int, ended bool) dockUsageWindow {
		return dockUsageWindow{Name: "7 days", UsedPercent: pct, Stale: ended}
	}
	cases := []struct {
		name    string
		age     time.Duration
		windows []dockUsageWindow
		limit   bool
		old     bool
		needs   bool
		ageNote string
		availab string
	}{
		{name: "recent and high is not old", age: 10 * time.Minute, windows: []dockUsageWindow{win(95, false)}, availab: "available"},
		{name: "old and low is age only", age: 32 * time.Hour, windows: []dockUsageWindow{win(40, false)}, old: true, availab: "available"},
		{name: "old just under 70", age: 32 * time.Hour, windows: []dockUsageWindow{win(69, false)}, old: true, availab: "available"},
		{name: "old at 70", age: 32 * time.Hour, windows: []dockUsageWindow{win(10, false), win(70, false)}, old: true, needs: true, availab: "available",
			ageNote: "This reading is 32 h old and was near its limit; it may have changed."},
		{name: "old at 99", age: 32 * time.Hour, windows: []dockUsageWindow{win(99, false)}, old: true, needs: true, availab: "available",
			ageNote: "This reading is 32 h old and was near its limit; it may have changed."},
		{name: "old and used up is age only", age: 3 * time.Hour, windows: []dockUsageWindow{win(100, false)}, old: true, availab: "available"},
		{name: "old over 100 is age only", age: 3 * time.Hour, windows: []dockUsageWindow{win(104, false)}, old: true, availab: "available"},
		{name: "old with one window used up and one at 80 is age only", age: 32 * time.Hour, windows: []dockUsageWindow{win(100, false), win(80, false)}, old: true, availab: "available"},
		{name: "old with a used-up window that has ended and one at 80", age: 32 * time.Hour, windows: []dockUsageWindow{win(100, true), win(80, false)}, old: true, needs: true, availab: "available",
			ageNote: "This reading is 32 h old and was near its limit; it may have changed."},
		{name: "old with a high window that has ended", age: 32 * time.Hour, windows: []dockUsageWindow{win(90, true), win(20, false)}, old: true, availab: "available"},
		{name: "windows ended stays neutral", age: 32 * time.Hour, windows: []dockUsageWindow{win(90, true)}, old: true, availab: "stale"},
		{name: "old at 50 on a route at a limit is age only", age: 50 * time.Hour, windows: []dockUsageWindow{win(50, false)}, limit: true, old: true, availab: "available"},
		{name: "old at 80 on a route at a limit is age only", age: 50 * time.Hour, windows: []dockUsageWindow{win(80, false)}, limit: true, old: true, availab: "available"},
		{name: "recent on a route at a limit is not about age", age: 5 * time.Minute, windows: []dockUsageWindow{win(5, false)}, limit: true, availab: "available"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := dockUsageTarget{Availability: tc.availab, AgeSeconds: age(tc.age), Windows: tc.windows}
			route := dockRoute{Key: "route-example", Usage: u}
			if tc.limit {
				route.Attention = "limit"
			}
			r := dockReport{
				Loops:  []dockLoop{{Chain: dockChain{Entries: []dockChainEntry{{Route: "route-example", Usage: u}}}}},
				Routes: []dockRoute{route},
			}
			dockMarkOldUsage(&r, defaultStaleAfter)
			for where, got := range map[string]dockUsageTarget{"chain": r.Loops[0].Chain.Entries[0].Usage, "route": r.Routes[0].Usage} {
				if got.Old != tc.old || got.NeedsPerson != tc.needs || got.AgeNote != tc.ageNote {
					t.Errorf("%s: old %v needsPerson %v note %q, want %v %v %q", where, got.Old, got.NeedsPerson, got.AgeNote, tc.old, tc.needs, tc.ageNote)
				}
			}
		})
	}
}

func TestDockOldUsageHeaderIgnoresInactiveLoops(t *testing.T) {
	age := func(d time.Duration) *int64 { s := int64(d / time.Second); return &s }
	reading := func(d time.Duration) dockUsageTarget {
		return dockUsageTarget{Availability: "stale", AgeSeconds: age(d), Windows: []dockUsageWindow{{Name: "7 days", UsedPercent: 20, Stale: true}}}
	}
	weeks, hours := 21*24*time.Hour, 3*time.Hour
	archivedAt := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	r := dockReport{
		Loops: []dockLoop{
			{Name: "example-archived", Archived: &archiveView{At: archivedAt}, Chain: dockChain{Entries: []dockChainEntry{{Route: "route-retired", Usage: reading(weeks)}}}},
			{Name: "example-stopped", State: "stopped", Chain: dockChain{Entries: []dockChainEntry{{Route: "route-stopped", Usage: reading(weeks)}}}},
			{Name: "example-live", State: "supervising", Chain: dockChain{Entries: []dockChainEntry{{Route: "route-live", Usage: reading(hours)}}}},
		},
		Routes: []dockRoute{
			{Key: "route-retired", Usage: reading(weeks)},
			{Key: "route-stopped", Usage: reading(weeks)},
			{Key: "route-live", Usage: reading(hours)},
		},
	}
	dockMarkOldUsage(&r, defaultStaleAfter)
	if r.OldestUsageAgeSeconds == nil || *r.OldestUsageAgeSeconds != *age(hours) {
		got := int64(-1)
		if r.OldestUsageAgeSeconds != nil {
			got = *r.OldestUsageAgeSeconds
		}
		t.Fatalf("header age %d s, want the live loop's %d s", got, *age(hours))
	}
	if !r.Loops[0].Chain.Entries[0].Usage.Old || !r.Routes[0].Usage.Old || !r.Routes[1].Usage.Old {
		t.Errorf("inactive readings not marked old where shown")
	}

	r.Loops, r.Routes, r.OldestUsageAgeSeconds = r.Loops[:2], r.Routes[:2], nil
	dockMarkOldUsage(&r, defaultStaleAfter)
	if r.OldestUsageAgeSeconds != nil {
		t.Errorf("header age %d from inactive loops only", *r.OldestUsageAgeSeconds)
	}
}
