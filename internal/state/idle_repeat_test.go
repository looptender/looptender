package state

import (
	"fmt"
	"os"
	"path/filepath"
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
	if err != nil || r == nil || r.Last != nil || len(r.Days) != 0 {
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
