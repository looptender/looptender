package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEarlyChecksStopAfterFiveIdleWakesThatChangedNothing(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	wake := func(before, after string, notice bool) bool {
		t.Helper()
		r, err := LoadEarlyChecks(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := SaveEarlyChecks(dir, r.AfterWake(IdleWake{Before: before, After: after, Notice: notice, At: at})); err != nil {
			t.Fatal(err)
		}
		return EarlyChecksOff(dir)
	}
	if EarlyChecksOff(dir) {
		t.Fatal("off with nothing on record")
	}
	for i := 1; i <= MaxUnchangedEarlyChecks; i++ {
		if wake("same", "same", false) {
			t.Fatalf("off at wake %d", i)
		}
	}
	if !wake("same", "same", false) || !wake("same", "same", false) {
		t.Fatal("still on after five wakes that changed nothing")
	}
	if wake("changed", "changed", false) {
		t.Fatal("a change did not turn early checks on again")
	}
	for range MaxUnchangedEarlyChecks {
		wake("changed", "changed", false)
	}
	if !EarlyChecksOff(dir) || wake("changed", "changed", true) {
		t.Fatal("a wake that carries a lane's error did not start the count over")
	}
}

func TestEarlyChecksAreOffWhenTheCountCannotBeRead(t *testing.T) {
	for name, raw := range map[string]string{
		"malformed":       "{",
		"a later version": `{"version":2,"facts":"same","unchanged":0}`,
		"negative":        `{"version":1,"facts":"same","unchanged":-1}`,
		"no facts":        `{"version":1,"unchanged":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, EarlyChecksFileName), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if !EarlyChecksOff(dir) {
				t.Fatal("on without a readable count")
			}
		})
	}
}

func TestOnlyShortTurnsCountTowardsTurningEarlyChecksOff(t *testing.T) {
	sent := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		sent, ended time.Time
		want        int
	}{
		{"just under two minutes", sent, sent.Add(ShortTurn - time.Millisecond), 5},
		{"two minutes", sent, sent.Add(ShortTurn), 0},
		{"longer", sent, sent.Add(time.Hour), 0},
		{"no end on record", sent, time.Time{}, 5},
		{"no send on record", time.Time{}, sent.Add(time.Hour), 5},
		{"an end before the send", sent, sent.Add(-time.Hour), 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := EarlyChecks{Version: EarlyChecksVersion, Facts: "same", Unchanged: 4, LastWakeAt: tc.sent}
			if got := r.AfterWake(IdleWake{Before: "same", After: "same", LastTurnEnded: tc.ended, At: sent.Add(2 * time.Hour)}); got.Unchanged != tc.want {
				t.Fatalf("count %d, want %d", got.Unchanged, tc.want)
			}
		})
	}
}
