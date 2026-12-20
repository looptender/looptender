package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProgressHeldIntervals(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return start.Add(time.Duration(m) * time.Minute) }
	f := File{Enabled: true, Paused: true, UpdatedAt: at(10)}
	f.recordProgressHold(dir, at(20))
	f.UpdatedAt, f.AwaitingUser = at(20), true
	f.recordProgressHold(dir, at(25))
	f.UpdatedAt, f.Paused = at(25), false
	f.recordProgressHold(dir, at(30))
	f.UpdatedAt = at(40)
	if got := f.ProgressHeld(dir, at(15), at(50)); got != 25*time.Minute {
		t.Fatalf("partial previous hold and current hold: %s", got)
	}
	f.recordProgressHold(dir, at(60))
	f.UpdatedAt, f.AwaitingUser = at(60), false
	if spans := progressHolds(dir, f.UpdatedAt); len(spans) != 2 {
		t.Fatalf("expected two distinct holds: %+v", spans)
	}
	for _, tt := range []struct{ since, until, want int }{
		{0, 70, 40}, {15, 45, 20}, {31, 39, 0}, {40, 60, 20}, {60, 80, 0}, {0, 10, 0},
	} {
		if got := f.ProgressHeld(dir, at(tt.since), at(tt.until)); got != time.Duration(tt.want)*time.Minute {
			t.Errorf("%+v: %s", tt, got)
		}
	}
}

func TestProgressHeldRequiresEvidence(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	end := at.Add(time.Hour)
	for _, f := range []File{
		{Enabled: true}, {Enabled: true, Stop: true, Paused: true}, {Enabled: true, AwaitingUser: true, Completed: true}, {Paused: true},
	} {
		f.UpdatedAt = at
		f.recordProgressHold(dir, end)
		if f.ProgressHeld(dir, at, end) != 0 || len(progressHolds(dir, end)) != 0 {
			t.Fatalf("counted a non-hold: %+v", f)
		}
	}
	f := File{Enabled: true, UpdatedAt: end}
	for _, data := range []string{
		"invalid", `[{"from":"2030-01-01T00:00:00Z","until":"2030-01-01T01:01:00Z"}]`,
		`[{"from":"2030-01-01T00:00:00Z","until":"2030-01-01T00:30:00Z"},{"from":"2030-01-01T00:20:00Z","until":"2030-01-01T00:40:00Z"}]`,
	} {
		if err := os.WriteFile(filepath.Join(dir, progressHoldsName), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := f.ProgressHeld(dir, at, end); got != 0 {
			t.Fatalf("granted %s from invalid evidence", got)
		}
	}
}

func TestProgressHeldKeepsOnlyRecentIntervals(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	f := File{Enabled: true, Paused: true, UpdatedAt: start}
	for range maxProgressHolds + 1 {
		f.recordProgressHold(dir, f.UpdatedAt.Add(time.Minute))
		f.UpdatedAt = f.UpdatedAt.Add(2 * time.Minute)
	}
	if got := f.ProgressHeld(dir, start, f.UpdatedAt); got != maxProgressHolds*time.Minute {
		t.Fatalf("retained %s", got)
	}
	if got := f.ProgressHeld(dir, start, start.Add(time.Minute)); got != 0 {
		t.Fatalf("oldest interval still counted: %s", got)
	}
}

func TestProgressHeldWriteFailurePreservesStop(t *testing.T) {
	dir := t.TempDir()
	before, err := Update(dir, func(f *File) { f.Enabled, f.Paused = true, true })
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, progressHoldsName), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(dir, func(f *File) { f.Stop = true }); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil || !f.Stop || !f.Paused || f.ProgressHeld(dir, before.UpdatedAt, f.UpdatedAt) != 0 {
		t.Fatalf("failed hold record affected stop: %+v %v", f, err)
	}
}
