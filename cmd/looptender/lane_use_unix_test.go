//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestStatusAndTimelineShowThatNoLaneIsWorking(t *testing.T) {
	f := newFixture(t)
	script, resumed := filepath.Join(f.dir, "status.sh"), filepath.Join(f.dir, "resumed")
	write(t, script, "#!/bin/sh\necho '{\"state\":\"idle\"}'\n", 0o700)
	config := func(progress string) {
		write(t, f.cfg, fmt.Sprintf(`version: 1
loop:
  name: example-loop
  state_dir: state
  adapter: process
  process:
    status_command: [%q]
    resume_command: [touch, %q]
  network: {check: "off"}
  prompt: Continue the fictional task.
  progress: {%s}
`, script, resumed, progress), 0o600)
	}
	config("lane_slots: 4")
	f.run("enable")
	start := time.Now().UTC().Add(-4 * time.Hour).Truncate(time.Second)
	tick := func(m int) {
		t.Helper()
		code, out, errs := f.run("tick", "--now", start.Add(time.Duration(m)*time.Minute).Format(time.RFC3339))
		if code != exitOK {
			t.Fatalf("+%dm: exit %d: %s%s", m, code, out, errs)
		}
	}
	status := func() (string, *laneUseStatus) {
		t.Helper()
		_, text, _ := f.run("status")
		_, raw, _ := f.run("status", "--json")
		var out struct {
			LaneUse *laneUseStatus `json:"laneUse"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return text, out.LaneUse
	}

	if text, u := status(); !strings.Contains(text, "\nlanes: not verified at the last check\n") || u == nil || u.Verified || u.Working != nil || u.Slots != 4 {
		t.Fatalf("before a check: %+v\n%s", u, text)
	}
	for m := 0; m <= 60; m += 5 {
		tick(m)
	}
	text, u := status()
	if !strings.Contains(text, "\nlanes: 0 of 4 working, none for 1h0m; told with the last wake\n") {
		t.Fatalf("status:\n%s", text)
	}
	if u == nil || !u.Verified || u.Working == nil || *u.Working != 0 || u.NoneSince == nil || !u.NoneSince.Equal(start) || u.LineSentAt == nil || !u.LineSentAt.Equal(start.Add(time.Hour)) {
		t.Fatalf("%+v", u)
	}

	_, raw, _ := f.run("timeline", "--json")
	var tl timelineReport
	if err := json.Unmarshal([]byte(raw), &tl); err != nil {
		t.Fatal(err)
	}
	marked, wakes := 0, 0
	for _, e := range tl.Events {
		if containsString(e.Kinds, "wake") {
			wakes++
		}
		if e.LanesLine {
			marked++
			if e.At.Before(start.Add(30*time.Minute)) || !strings.Contains(e.Description, "the line that no lane is working") {
				t.Fatalf("%+v", e)
			}
		}
	}
	if marked != 7 || wakes != 13 {
		t.Fatalf("%d of %d wakes marked", marked, wakes)
	}

	f.run("pause")
	tick(65)
	if text, u := status(); !strings.Contains(text, "\nlanes: not verified at the last check\n") || u.Verified || u.NoneSince != nil {
		t.Fatalf("paused: %+v\n%s", u, text)
	}
	config("")
	if text, u := status(); u != nil || strings.Contains(text, "\nlanes: ") {
		t.Fatalf("without the key: %+v\n%s", u, text)
	}
}

func TestLaneUseWords(t *testing.T) {
	n := func(v int) *int { return &v }
	at := time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)
	for want, s := range map[string]laneUseStatus{
		"lanes: 2 of 4 working":                                        {Working: n(2), Slots: 4, Verified: true},
		"lanes: 0 of 4 working":                                        {Working: n(0), Slots: 4, Verified: true, NoneSince: &at},
		"lanes: 0 of 4 working, none for 1h35m":                        {Working: n(0), Slots: 4, Verified: true, NoneSince: &at, noneFor: 95*time.Minute + 20*time.Second},
		"lanes: 0 of 4 working, none for 40m; told with the last wake": {Working: n(0), Slots: 4, Verified: true, NoneSince: &at, noneFor: 40 * time.Minute, withLastWake: true},
		"lanes: not verified at the last check":                        {Working: n(1), Slots: 4},
	} {
		if got := s.line(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestLaneEventsSkipDryRunsAndBadLines(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)
	n, yes := 0, true
	for i, ev := range []state.Event{
		{Event: "tick", Action: "wake", LanesLine: true, LanesWorking: &n, LanesVerified: &yes},
		{Event: "tick", Action: "none", LanesWorking: &n, LanesVerified: &yes},
		{Event: "pause"},
		{Event: "tick", Action: "wake", Extra: map[string]any{"dryRun": true}},
	} {
		ev.At = at.Add(time.Duration(i) * time.Minute)
		if err := state.Append(dir, ev); err != nil {
			t.Fatal(err)
		}
	}
	log, err := os.OpenFile(filepath.Join(dir, state.LogName), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	log.WriteString("{\n")
	log.Close()
	got := readLaneEvents(dir)
	if got.last == nil || !got.last.At.Equal(at.Add(time.Minute)) || !got.lineSentAt.Equal(at) || !got.lastWakeAt.Equal(at) || len(got.lines) != 1 {
		t.Fatalf("%+v", got)
	}
}
