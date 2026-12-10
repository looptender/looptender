package main

import (
	"strings"
	"testing"
	"time"
)

func TestDockCheckAgeHasNoStaleBadge(t *testing.T) {
	old := func(st *statusOut) {
		at := dockNow.Add(-45 * time.Minute)
		st.State.CheckedAt, st.State.LastCheck.At = at, at
	}
	on := dockEvidence{controls: &clientControls{Enabled: true}, status: old}.input()
	paused := dockEvidence{controls: &clientControls{Enabled: true, Paused: true}, status: old}.input()
	paused.Entry.ID, paused.Entry.Loop = "loop_0123456789abcdef0123456789abcde3", "example-paused"
	paused.Client.Snapshot.Loop = "example-paused"
	r := buildDockReport([]dockInput{on, paused}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)

	l := dockLoopNamed(t, r, "example-loop")
	if l.State != "not_checked_recently" || l.Phrase != "Not checked recently" || l.LastCheck.Text != "Checked; sent nothing · 45 min ago" {
		t.Errorf("on: %q %q %q", l.State, l.Phrase, l.LastCheck.Text)
	}
	p := dockLoopNamed(t, r, "example-paused")
	if p.State != "paused" || p.LastCheck.Availability != "stale" || p.LastCheck.Text != "Checked; sent nothing · 45 min ago" {
		t.Errorf("paused: %q %+v", p.State, p.LastCheck)
	}
	for _, w := range r.Worth {
		if w.Loop == "example-paused" {
			t.Errorf("an old check of a paused loop is not worth a line: %+v", w)
		}
	}

	js := dockUIText(t, "dock.js")
	if strings.Contains(js, `tag("stale", "Stale")`) {
		t.Error(`dock.js still draws a "Stale" badge beside a check's age`)
	}
	if !strings.Contains(js, `summary.appendChild(el("span", "sub work-age", (l.lastCheck && l.lastCheck.text) || "Last check unknown"));`) {
		t.Error("the row's age must be plain text")
	}
}
