package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIdleRepeatRecordCount(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 11, d, 23, 59, 0, 0, time.UTC) }
	var f IdleRepeatRecord
	f.Count(false, false, day(16))
	f.Count(true, true, day(16))
	f.Count(true, false, day(16))
	f.Count(false, true, day(16)) // would-wait without unchanged cannot be: not counted
	f.Count(true, true, day(17))
	f.Count(true, true, day(15)) // a clock set back counts into the newest day
	want := []IdleRepeatDay{{Day: "2026-11-16", Wakes: 4, Unchanged: 2, WouldWait: 1}, {Day: "2026-11-17", Wakes: 2, Unchanged: 2, WouldWait: 2}}
	if fmt.Sprint(f.Days) != fmt.Sprint(want) {
		t.Fatalf("days %+v, want %+v", f.Days, want)
	}
	// The history is bounded as the spaced-wake history is.
	var g IdleRepeatRecord
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := range IdleSpacedDaysKept + 9 {
		g.Count(true, false, start.AddDate(0, 0, i))
	}
	if n := len(g.Days); n != IdleSpacedDaysKept || g.Days[0].Day != start.AddDate(0, 0, 9).Format(time.DateOnly) {
		t.Fatalf("kept %d days from %s", n, g.Days[0].Day)
	}
}

// The record is its own file: absent reads as empty, it survives a save and
// load, and state.json is neither read nor written for it.
func TestIdleRepeatRecordFile(t *testing.T) {
	dir := t.TempDir()
	r, err := LoadIdleRepeat(dir)
	if err != nil || r == nil || r.Version != IdleRepeatVersion || r.Last != nil || len(r.Days) != 0 {
		t.Fatalf("absent record: %+v %v", r, err)
	}
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	r.Count(true, true, at)
	r.Last = &IdleRepeat{Facts: "example", ReplayWakeAt: at, ReplayUnchanged: 2}
	if err := SaveIdleRepeat(dir, r); err != nil {
		t.Fatal(err)
	}
	got, err := LoadIdleRepeat(dir)
	if err != nil || fmt.Sprint(got.Days) != fmt.Sprint(r.Days) || got.Last == nil || *got.Last != *r.Last {
		t.Fatalf("after save: %+v %v", got, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != IdleRepeatFileName {
		t.Fatalf("files: %v", entries)
	}
	if err := os.WriteFile(filepath.Join(dir, IdleRepeatFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdleRepeat(dir); err == nil {
		t.Fatal("a malformed record loaded")
	}
}

// A record that is not this build's, or that could not have been counted, is
// not loaded: status shows it as unavailable and no check adds to it.
func TestIdleRepeatRecordValidation(t *testing.T) {
	days := func(n int) string {
		var b []string
		start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		for i := range n {
			b = append(b, fmt.Sprintf(`{"day":%q,"wakes":1}`, start.AddDate(0, 0, i).Format(time.DateOnly)))
		}
		return "[" + strings.Join(b, ",") + "]"
	}
	for _, c := range []struct {
		name, raw string
		ok        bool
	}{
		{"this version, empty", `{"version":1}`, true},
		{"this version, counted", `{"version":1,"last":{"facts":"example","replayUnchanged":2},"days":[{"day":"2026-11-15","wakes":4,"unchanged":3,"wouldWait":2},{"day":"2026-11-16","wakes":1}]}`, true},
		{"the most days kept", `{"version":1,"days":` + days(IdleSpacedDaysKept) + `}`, true},
		{"no version", `{"days":[{"day":"2026-11-16","wakes":1}]}`, false},
		{"a later version", `{"version":2,"days":[{"day":"2026-11-16","wakes":1}]}`, false},
		{"more days than are kept", `{"version":1,"days":` + days(IdleSpacedDaysKept+1) + `}`, false},
		{"a day that is not a date", `{"version":1,"days":[{"day":"2026-13-40","wakes":1}]}`, false},
		{"a day in another form", `{"version":1,"days":[{"day":"16 Nov","wakes":1}]}`, false},
		{"days out of order", `{"version":1,"days":[{"day":"2026-11-16","wakes":1},{"day":"2026-11-15","wakes":1}]}`, false},
		{"a day twice", `{"version":1,"days":[{"day":"2026-11-16","wakes":1},{"day":"2026-11-16","wakes":1}]}`, false},
		{"a negative count", `{"version":1,"days":[{"day":"2026-11-16","wakes":-1}]}`, false},
		{"a negative would-wait", `{"version":1,"days":[{"day":"2026-11-16","wakes":2,"unchanged":1,"wouldWait":-1}]}`, false},
		{"more unchanged than wakes", `{"version":1,"days":[{"day":"2026-11-16","wakes":1,"unchanged":2}]}`, false},
		{"more would-wait than unchanged", `{"version":1,"days":[{"day":"2026-11-16","wakes":3,"unchanged":1,"wouldWait":2}]}`, false},
		{"a negative replay count", `{"version":1,"last":{"facts":"example","replayUnchanged":-1}}`, false},
		{"an oversized digest", `{"version":1,"last":{"facts":"` + strings.Repeat("a", 129) + `"}}`, false},
		{"not an object", `[]`, false},
		{"larger than the bound", `{"version":1,"days":[]` + strings.Repeat(" ", 17<<10) + `}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, IdleRepeatFileName), []byte(c.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			r, err := LoadIdleRepeat(dir)
			if (err == nil) != c.ok || (err == nil) != (r != nil) {
				t.Fatalf("loaded %+v, error %v, want ok=%v", r, err, c.ok)
			}
			if err != nil && strings.Contains(err.Error(), "example") {
				t.Fatalf("error quotes the record: %v", err)
			}
		})
	}
}

// A saved record carries this build's version, whatever it was given, and
// what Count builds always loads again.
func TestIdleRepeatRecordSavesItsVersion(t *testing.T) {
	dir := t.TempDir()
	r := &IdleRepeatRecord{}
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := range IdleSpacedDaysKept + 5 {
		r.Count(true, i%2 == 0, start.AddDate(0, 0, i))
	}
	r.Count(true, true, start) // a clock set back
	if err := SaveIdleRepeat(dir, r); err != nil {
		t.Fatal(err)
	}
	got, err := LoadIdleRepeat(dir)
	if err != nil || got.Version != IdleRepeatVersion || len(got.Days) != IdleSpacedDaysKept {
		t.Fatalf("%+v %v", got, err)
	}
}
