package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
)

func TestStudioLoopDiagnosticsActivityParity(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	fx.w.h.changes = nil
	cfg, err := config.Load(fx.bbOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	for i, reason := range []string{"idle_unchanged", "child_busy", "idle_unchanged"} {
		at := fx.now.Add(time.Duration(i-6) * time.Minute)
		appendTimelineRecord(t, cfg.Loop.StateDir, savingsTick(at, "none", reason))
	}
	for i, retry := range []string{"none", "queued", "retried"} {
		r := savingsTick(fx.now.Add(time.Duration(i-3)*time.Minute), "reprompt", "idle")
		r.TurnRetry = retry
		appendTimelineRecord(t, cfg.Loop.StateDir, r)
	}
	activity, u, status := readActivityParity(t, fx)
	for _, phrase := range []string{
		"3 wakes withheld: 2 because the session was idle and no commit or tracked-file change was seen (untracked files are not counted), 1 because lanes are working",
		"3 messages sent: 1 re-prompt, 2 retries",
	} {
		if !strings.Contains(activity, phrase) {
			t.Errorf("classic Usage missing %q in %s", phrase, activity)
		}
	}
	if u.Silent != "3" || u.Withheld != "3" || u.Sent != "3" || u.Breakdown == nil ||
		!slices.Equal(u.Breakdown.Withheld, []studioUsageRow{{"idle_unchanged", "2"}, {"child_busy", "1"}}) ||
		!slices.Equal(u.Breakdown.Sent, []studioUsageRow{{"reprompt", "1"}, {"turn_retry", "2"}}) {
		t.Errorf("Studio activity %+v with rows %+v", u, u.Breakdown)
	}
	want := savingsReason{Reason: "idle_unchanged", Count: 2, Text: "the session was idle and no commit or tracked-file change was seen (untracked files are not counted)"}
	for _, counts := range []savingsCounts{status.Savings.ChecksSentNothing, status.Savings.WithheldWakes} {
		if !slices.Contains(counts.ByReason, want) {
			t.Errorf("status missing %+v in %+v", want, counts.ByReason)
		}
	}
}

func TestQueuedNudgeUsage(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	fx.w.h.changes = nil
	cfg, err := config.Load(fx.bbOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range []struct{ action, cause string }{
		{"nudge", "stall"},
		{"none", incident.QueueDeferredCause},
		{"none", incident.QueueDeferredCause},
		{"await_user", incident.QueueStallCause},
	} {
		at := fx.now.Add(time.Duration(i-4) * time.Hour)
		r := savingsSeen(savingsTick(at, row.action, row.cause), "active")
		if i > 0 {
			r.Observation.Queued = 1
		}
		if row.action == "await_user" {
			r.ControlAfter.AwaitingUser = true
		}
		appendTimelineRecord(t, cfg.Loop.StateDir, r)
	}
	activity, u, status := readActivityParity(t, fx)
	for _, phrase := range []string{
		"3 checks sent nothing: 2 because input was already queued when a nudge was due, 1 because the stall countdown ended after skips for queued input",
		"No wakes were withheld this week.",
		"1 message sent: 1 nudge",
	} {
		if !strings.Contains(activity, phrase) {
			t.Errorf("classic Usage missing %q in %s", phrase, activity)
		}
	}
	if u.Silent != "3" || u.Withheld != "0" || u.Sent != "1" || u.Breakdown == nil ||
		len(u.Breakdown.Withheld) != 0 || !slices.Equal(u.Breakdown.Sent, []studioUsageRow{{"nudge", "1"}}) {
		t.Errorf("Studio activity %+v with rows %+v", u, u.Breakdown)
	}
	want := savingsReason{Reason: incident.QueueDeferredCause, Count: 2, Text: "input was already queued when a nudge was due"}
	if !slices.Contains(status.Savings.ChecksSentNothing.ByReason, want) || len(status.Savings.WithheldWakes.ByReason) != 0 {
		t.Errorf("unexpected status counts %+v", status.Savings)
	}
}

func readActivityParity(t *testing.T, fx studioClassicParityFixture) (string, studioLoopUsage, statusOut) {
	t.Helper()
	before := snapshotTree(t, fx.root)
	classic := fx.w.dockPage("GET", dockUsagePath, "", nil)
	var page dockUsagePage
	if classic.Code != 200 || json.Unmarshal(classic.Body.Bytes(), &page) != nil {
		t.Fatal("classic Usage unavailable")
	}
	var activity string
	for _, l := range page.Loops {
		if l.Key == fx.bbOwnKey {
			activity = strings.Join(l.Did, " ")
		}
	}
	result := fx.w.request("GET", studioWorkPrefix+fx.bbOwnKey+"/diagnostics?identifiers=1", "", nil)
	var selected studioLoopDiagnostics
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &selected) != nil {
		t.Fatal("Studio diagnostics unavailable")
	}
	studioValidateServed(t, "loopDiagnostics", result.Body.Bytes())
	code, raw, errs := setupCommand(t, "status", "-c", fx.bbOwnCfg, "--json", "--now", fx.now.Format(time.RFC3339))
	var status statusOut
	if code != 0 || json.Unmarshal([]byte(raw), &status) != nil {
		t.Fatalf("status unavailable (%d): %s", code, errs)
	}
	if before != snapshotTree(t, fx.root) {
		t.Error("read changed fixture files")
	}
	return activity, selected.Usage, status
}
