package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusSaysWhenHistoryIsMissing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, dir string, at time.Time)
		reason string
		sent   int
	}{
		{"never ran a check", func(*testing.T, string, time.Time) {}, "", 0},
		{"history missing after a check in the state", func(t *testing.T, dir string, at time.Time) {
			if err := state.Save(dir, state.File{CheckedAt: at}); err != nil {
				t.Fatal(err)
			}
		}, "record_missing", 0},
		{"history missing after a check in the daily summary", func(t *testing.T, dir string, at time.Time) {
			if err := state.RecordActivityRollup(dir, state.ActivityCheck{At: at, Action: "wake", Cause: "idle", Outcome: "succeeded"}); err != nil {
				t.Fatal(err)
			}
		}, "record_missing", 0},
		{"history unreadable", func(t *testing.T, dir string, _ time.Time) {
			if err := os.WriteFile(filepath.Join(dir, incident.FileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "record_unreadable", 0},
		{"history present", func(t *testing.T, dir string, at time.Time) {
			appendTimelineRecord(t, dir, savingsTick(at, "wake", "idle"))
		}, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateRoutePlanEnv(t)
			fx := setupStudioClassicParityFixture(t)
			cfg, err := config.Load(fx.bbOwnCfg)
			if err != nil {
				t.Fatal(err)
			}
			dir := cfg.Loop.StateDir
			if err := state.Save(dir, state.File{}); err != nil {
				t.Fatal(err)
			}
			tc.change(t, dir, fx.now.Add(-time.Hour))
			_, studio, status := readActivityParity(t, fx)
			code, text, errs := setupCommand(t, "status", "-c", fx.bbOwnCfg, "--now", fx.now.Format(time.RFC3339))
			if code != 0 {
				t.Fatalf("status exited %d: %s", code, errs)
			}
			s := status.Savings
			if s.History.Reason != tc.reason || s.WithheldWakes.Reason != tc.reason || s.ChecksSentNothing.Reason != tc.reason || s.Sends.Reason != tc.reason || s.Resets.Reason != tc.reason {
				t.Errorf("reasons: %+v", s)
			}
			if tc.reason == "" {
				if s.ChecksSentNothing.Total == nil || *s.ChecksSentNothing.Total != 0 || s.Sends.Total == nil || *s.Sends.Total != tc.sent || !strings.Contains(text, "checks that sent nothing: 0 checks") {
					t.Errorf("counts: %+v\n%s", s, text)
				}
				if tc.sent == 0 && !strings.Contains(text, "last check: never") {
					t.Errorf("a new loop does not say it never ran:\n%s", text)
				}
				return
			}
			if s.WithheldWakes.Total != nil || s.ChecksSentNothing.Total != nil || s.Sends.Total != nil || s.Resets.Availability != "unavailable" || s.Estimate.Reason != tc.reason {
				raw, _ := json.Marshal(s)
				t.Errorf("a count was given: %s", raw)
			}
			if studio.Silent != "Unavailable" || studio.Sent != "Unavailable" {
				t.Errorf("Studio: %+v", studio)
			}
			why := map[string]string{"record_missing": "incidents.json is missing", "record_unreadable": "incidents.json could not be read"}[tc.reason]
			for _, line := range []string{"withheld wakes: ", "checks that sent nothing: ", "sends: ", "session resets: "} {
				if !strings.Contains(text, "  "+line+"unavailable; "+why) {
					t.Errorf("status lacks %q with %q:\n%s", line, why, text)
				}
			}
		})
	}
}
