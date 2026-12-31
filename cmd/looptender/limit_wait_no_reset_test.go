package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestALimitWaitWithNoResetSaysSinceWhen(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	rec := &state.LimitWaitReport{Target: "codex-main", Since: now.Add(-7 * time.Hour), DetectedAt: now.Add(-time.Hour), Outcome: state.LimitWaitRequested, Reason: "limit_no_fallback", ReportSection: "present", Reports: 1}
	s := describeLimitWait(rec, config.Loop{}, "", now)
	if s.State != "reported" || s.ResetsAt != nil || s.ResetPassed || s.Since == nil || !s.Since.Equal(rec.Since) {
		t.Fatalf("%+v", s)
	}
	var out bytes.Buffer
	printLimitWait(&out, s)
	if text := out.String(); !strings.Contains(text, "no reported reset") || !strings.Contains(text, "tried again") || strings.Contains(text, "0001-01-01") {
		t.Fatalf("%s", text)
	}
	for held, want := range map[string]string{"": "not held", "paused": "before the hold (paused)"} {
		r := &doctorReport{}
		doctorRoutes(r, &config.Config{}, "example.yaml", state.File{LimitWaitReport: rec}, true, held, now)
		found := false
		for _, c := range r.Checks {
			found = found || strings.Contains(c.Message, "no reported reset") && strings.Contains(c.Message, want)
		}
		if !found {
			t.Fatalf("held %q: %+v", held, r.Checks)
		}
	}
}
