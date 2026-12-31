package main

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusShowsALoopThatFinishesNoTurnOnlyOnceItIsDueAndNotHeld(t *testing.T) {
	since := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	record := state.QuietLoop{Target: "primary", Since: since, CountedFrom: since, LastAt: since.Add(3 * time.Hour), Cause: "message_queued"}
	dir := t.TempDir()
	if err := state.SaveQuietLoop(dir, &record); err != nil {
		t.Fatal(err)
	}
	if got := quietLoopOf(dir, ""); got != nil {
		t.Fatalf("shown before it is due: %+v", got)
	}
	record.DueAt = since.Add(2 * time.Hour)
	if err := state.SaveQuietLoop(dir, &record); err != nil {
		t.Fatal(err)
	}
	if got := quietLoopOf(dir, "paused"); got != nil {
		t.Fatalf("shown on a held loop: %+v", got)
	}
	got := quietLoopOf(dir, "")
	if got == nil || !strings.Contains(got.line(), "since 2026-03-06T09:00:00Z (3h") || !strings.Contains(got.line(), "nobody was told by a report") {
		t.Fatalf("%+v", got)
	}
}

func TestDoctorWarnsWhenTheOnlyReportChannelCannotCarryAnError(t *testing.T) {
	for name, c := range map[string]struct {
		rep  *config.Report
		want int
	}{
		"bb-push":            {&config.Report{Format: "bb-push"}, 1},
		"control: telegram":  {&config.Report{Format: "telegram"}, 0},
		"control: no report": {nil, 0},
	} {
		var r doctorReport
		doctorReportChannel(&r, c.rep)
		if len(r.Checks) != c.want || c.want == 1 && (r.Checks[0].ID != "report.error_channel" || r.Checks[0].Status != "warning") {
			t.Errorf("%s: %+v", name, r.Checks)
		}
	}
}
