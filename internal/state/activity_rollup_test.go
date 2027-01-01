package state

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestActivityRollupClassifyAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if got, ok := LoadActivityRollup(dir); got != nil || ok {
		t.Fatalf("missing sidecar: got %+v, %v", got, ok)
	}

	base := time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)
	checks := []ActivityCheck{
		{At: base, Action: "wake", Cause: "idle", Outcome: "succeeded", ControlEnabled: true, ObservedIdle: true, ContextBytes: 512},
		{At: base.Add(time.Minute), Action: "none", Cause: "idle", Outcome: "succeeded", ControlEnabled: true, ObservedIdle: true},
		{At: base.Add(2 * time.Minute), Action: "none", Cause: "child_busy", Outcome: "succeeded", ControlEnabled: true, ObservedIdle: true},
		{At: base.Add(3 * time.Minute), Action: "none", Cause: "paused", Outcome: "succeeded", ControlEnabled: false, ObservedIdle: true},
		{At: base.Add(4 * time.Minute), Action: "nudge", Cause: "nudge_held", Outcome: "succeeded", ControlEnabled: true, ObservedIdle: false},
		{At: base.Add(5 * time.Minute), Action: "reprompt", Cause: "other", Outcome: "succeeded", TurnRetry: "retried"},
		{At: base.Add(6 * time.Minute), Action: "handoff", Cause: "limit_wait", Outcome: "succeeded"},
		{At: base.Add(7 * time.Minute), Action: "wake", Cause: "idle", Outcome: "failed", ContextBytes: 256},
		{At: base.Add(8 * time.Minute), Action: "wake", Cause: "idle", Outcome: "dry_run", DryRun: true, ContextBytes: 999},
		{At: base.Add(9 * time.Minute), Action: "wake", Cause: "start_refused", Outcome: "succeeded", ControlEnabled: true, ObservedIdle: true},
		{At: base.Add(24 * time.Hour), Action: "switch_back", Cause: "idle", Outcome: "succeeded"},
	}
	for _, c := range checks {
		if err := RecordActivityRollup(dir, c); err != nil {
			t.Fatalf("record %+v: %v", c, err)
		}
	}

	got, ok := LoadActivityRollup(dir)
	if !ok || got == nil {
		t.Fatalf("LoadActivityRollup failed")
	}
	if got.Version != ActivityRollupVersion || !got.Since.Equal(base) || !got.LastAt.Equal(base.Add(24*time.Hour)) {
		t.Fatalf("header: %+v", got)
	}
	wantDays := []ActivityRollupDay{
		{
			Day:               "2026-11-10",
			Sends:             map[string]int{"wake": 1, "turn_retry": 1, "handoff": 1},
			WithheldWakes:     map[string]int{"idle": 1, "child_busy": 1},
			ChecksSentNothing: map[string]int{"idle": 1, "child_busy": 1, "paused": 1, "nudge_held": 1, "start_refused": 1},
			ContextBlocks:     2,
			ContextBytes:      768,
		},
		{
			Day:   "2026-11-11",
			Sends: map[string]int{"switch_back": 1},
		},
	}
	if !reflect.DeepEqual(got.Days, wantDays) {
		t.Fatalf("days:\n%+v\nwant:\n%+v", got.Days, wantDays)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, ActivityRollupFileName))
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("file mode %o, want 0600", mode)
		}
	}
}

func TestActivityRollupPruningAdvancesSince(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 10, 1, 9, 30, 0, 0, time.UTC)
	for i := 0; i < ActivityRollupDaysKept+4; i++ {
		at := start.AddDate(0, 0, i)
		if err := RecordActivityRollup(dir, ActivityCheck{
			At:             at,
			Action:         "none",
			Cause:          "idle",
			Outcome:        "succeeded",
			ControlEnabled: true,
			ObservedIdle:   true,
		}); err != nil {
			t.Fatalf("day %d: %v", i, err)
		}
	}
	got, ok := LoadActivityRollup(dir)
	if !ok {
		t.Fatalf("LoadActivityRollup failed")
	}
	if len(got.Days) != ActivityRollupDaysKept {
		t.Fatalf("kept %d days, want %d", len(got.Days), ActivityRollupDaysKept)
	}
	if got.Days[0].Day != "2026-10-05" || got.Days[len(got.Days)-1].Day != "2026-11-04" {
		t.Fatalf("day span %s..%s", got.Days[0].Day, got.Days[len(got.Days)-1].Day)
	}
	wantSince := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	if !got.Since.Equal(wantSince) {
		t.Fatalf("since %s, want %s", got.Since, wantSince)
	}
}

func TestActivityRollupCorruptAndInvalidLoadsCleanly(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"not json", "{bad"},
		{"wrong version", `{"version":99,"since":"2026-11-10T00:00:00Z","days":[]}`},
		{"missing since", `{"version":1,"days":[]}`},
		{"lastAt before since", `{"version":1,"since":"2026-11-10T12:00:00Z","lastAt":"2026-11-10T11:00:00Z","days":[]}`},
		{"bad day format", `{"version":1,"since":"2026-11-10T00:00:00Z","days":[{"day":"yesterday"}]}`},
		{"unsorted days", `{"version":1,"since":"2026-11-10T00:00:00Z","days":[{"day":"2026-11-11"},{"day":"2026-11-10"}]}`},
		{"day before since", `{"version":1,"since":"2026-11-11T00:00:00Z","days":[{"day":"2026-11-10"}]}`},
		{"negative count", `{"version":1,"since":"2026-11-10T00:00:00Z","days":[{"day":"2026-11-10","sends":{"wake":-1}}]}`},
		{"negative context bytes", `{"version":1,"since":"2026-11-10T00:00:00Z","days":[{"day":"2026-11-10","contextBytes":-5}]}`},
		{"unknown field", `{"version":1,"since":"2026-11-10T00:00:00Z","extra":true,"days":[]}`},
		{"trailing garbage", `{"version":1,"since":"2026-11-10T00:00:00Z","days":[]}{}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ActivityRollupFileName), []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, ok := LoadActivityRollup(dir); got != nil || ok {
				t.Fatalf("expected (nil, false), got (%+v, %v)", got, ok)
			}
		})
	}
}
