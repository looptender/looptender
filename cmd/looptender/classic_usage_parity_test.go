package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestClassicUsageParity(t *testing.T) {
	_, _, accountsDir, _ := isolateRoutePlanEnv(t)
	dir, entry := clientFixture(t)
	const private = "fictional-private-goal"
	if err := os.WriteFile(filepath.Join(filepath.Dir(entry.ConfigPath), "private-missing-task.txt"), []byte(private), 0600); err != nil {
		t.Fatal(err)
	}
	var st state.File
	st.NoteContext(st.Target(), state.ContextReading{At: usageAt(4), UsedTokens: 12000, WindowTokens: 200000})
	st.NoteContext(st.Target(), state.ContextReading{At: usageAt(1), UsedTokens: 48000, WindowTokens: 200000})
	if err := state.Save(entry.StateDir, st); err != nil {
		t.Fatal(err)
	}
	appendTimelineRecord(t, entry.StateDir, savingsTick(usageAt(4), "none", "idle"))
	appendTimelineRecord(t, entry.StateDir, savingsTick(usageAt(3), "none", "child_busy"))
	appendTimelineRecord(t, entry.StateDir, savingsSeen(savingsTick(usageAt(2), "none", "limit_wait"), "limited"))
	appendTimelineRecord(t, entry.StateDir, savingsTick(usageAt(1), "wake", "idle"))

	d := dockReader{directory: dir, accountsDir: accountsDir, staleAfter: defaultStaleAfter, query: noDaemon, now: func() time.Time { return dockNow }, routerDir: t.TempDir()}
	raw, err := d.usageJSON()
	if err != nil {
		t.Fatal(err)
	}
	var page dockUsagePage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Loops) != 1 {
		t.Fatalf("classic Usage: %v, %d loops", err, len(page.Loops))
	}
	loop := page.Loops[0]
	did := strings.Join(loop.Did, " ")
	for _, want := range []string{"3 checks sent nothing", "1 because a usage limit", "2 wakes withheld", "1 message sent: 1 wake"} {
		if !strings.Contains(did, want) {
			t.Errorf("missing %q in %s", want, did)
		}
	}
	if !strings.Contains(strings.Join(loop.Window, " "), "48,000 of 200,000 tokens") {
		t.Errorf("classic window: %v", loop.Window)
	}
	if len(loop.Days) != 1 || loop.Days[0].Lowest != "12,000" || loop.Days[0].Last != "48,000" || loop.Days[0].Window != "200,000" {
		t.Errorf("classic context: %+v", loop.Days)
	}

	code, out, errs := setupCommand(t, "status", "-c", entry.ConfigPath, "--json", "--now", dockNow.Format(time.RFC3339))
	if code != 0 {
		t.Fatalf("status exited %d: %s", code, errs)
	}
	var got statusOut
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	s, c := got.Savings, got.ContextWindow
	if s.ChecksSentNothing.Total == nil || *s.ChecksSentNothing.Total != 3 ||
		!slices.ContainsFunc(s.ChecksSentNothing.ByReason, func(r savingsReason) bool { return r.Reason == "limit_wait" && r.Count == 1 }) {
		t.Errorf("checks: %+v", s.ChecksSentNothing)
	}
	if s.WithheldWakes.Total == nil || *s.WithheldWakes.Total != 2 ||
		s.Sends.Total == nil || *s.Sends.Total != 1 || !slices.Equal(s.Sends.ByKind, []savingsKind{{Kind: "wake", Count: 1}}) {
		t.Errorf("withheld: %+v, sends: %+v", s.WithheldWakes, s.Sends)
	}
	if c.UsedTokens == nil || *c.UsedTokens != 48000 || c.WindowTokens == nil || *c.WindowTokens != 200000 {
		t.Errorf("latest context: %+v", c)
	}
	if len(c.Days) != 1 || c.Days[0].Lowest != 12000 || c.Days[0].Last != 48000 || c.Days[0].WindowTokens != 200000 || c.Days[0].Count != 2 {
		t.Errorf("status context: %+v", c.Days)
	}
	if loop.Measurement.Availability != "unavailable" || got.UsageMeasurement.Availability != "unavailable" {
		t.Error("context readings alone must leave usage measurement unavailable")
	}
	if s.Estimate.Availability != "unavailable" || s.Estimate.Reason != "consumption_not_measured" ||
		s.Estimate.LowTokens != nil || s.Estimate.HighTokens != nil {
		t.Errorf("estimate: %+v", s.Estimate)
	}
	if strings.Contains(string(raw), private) || strings.Contains(out, private) || strings.Contains(string(raw), "thr_example") {
		t.Error("Usage exposed a thread identifier or a diagnostic exposed the prompt")
	}
}
