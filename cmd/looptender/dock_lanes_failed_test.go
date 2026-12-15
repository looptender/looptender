package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
)

func TestDockFailedLaneIsWorthKnowing(t *testing.T) {
	on := &clientControls{Enabled: true}
	failed := dockEvidence{controls: on}.input()
	failed.Entry.ID, failed.Entry.Loop = "loop_0123456789abcdef0123456789abcde1", "example-coordinator"
	failed.Client.Snapshot.Loop = "example-coordinator"
	failed.RunsKnown, failed.Runs = true, runsLoop{Blocker: runsBlocker{Availability: blockerListed,
		Children: []runsChild{{Ref: "child:example1", Status: "error"}, {Ref: "child:example2", Status: "active"}}}}
	working := dockEvidence{controls: on, blocker: blockerListed}.input()

	r := buildDockReport([]dockInput{failed, working}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)
	l := dockLoopNamed(t, r, "example-coordinator")
	if l.State != "supervising" || l.LanesFailed != "1 lane failed" {
		t.Fatalf("state %q, lanesFailed %q", l.State, l.LanesFailed)
	}
	if !strings.HasSuffix(l.PickerState, " · 1 lane failed") {
		t.Errorf("picker row: %q", l.PickerState)
	}
	if !strings.Contains(l.Detail, "1 lane failed, as of its last check; the loop is not held for a failed lane") {
		t.Errorf("page detail: %q", l.Detail)
	}
	if len(r.NeedsYou) != 0 || !r.AllClear {
		t.Errorf("a failed lane is not a need: %+v", r.NeedsYou)
	}
	if len(r.Worth) != 1 || r.Worth[0].Loop != "example-coordinator" || !strings.Contains(say(r.Worth[0].Text, dockNow), "1 lane failed") {
		t.Errorf("worth knowing: %+v", r.Worth)
	}
	if w := dockLoopNamed(t, r, "example-loop"); w.LanesFailed != "" || strings.Contains(w.PickerState, "failed") {
		t.Errorf("%+v", w)
	}

	before := failed
	before.Runs.Blocker.Availability = blockerBeforeHold
	held := dockEvidence{controls: &clientControls{Enabled: true, AwaitingUser: true}}.input()
	held.RunsKnown, held.Runs = true, failed.Runs
	r = buildDockReport([]dockInput{before, held}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)
	if l := dockLoopNamed(t, r, "example-coordinator"); l.LanesFailed != "" {
		t.Errorf("before a hold: %q", l.LanesFailed)
	}
	for _, w := range r.Worth {
		if strings.Contains(say(w.Text, dockNow), "lane failed") {
			t.Errorf("worth knowing: %+v", w)
		}
	}

	js := dockUIText(t, "dock.js")
	for _, want := range []string{
		`if (l.lanesFailed) status.appendChild(tag("needs", l.lanesFailed));`,
		`if (l.lanesFailed && tone === "good") tone = "warn";`,
		`pills.appendChild(tag("needs", l.lanesFailed));`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("dock.js lacks %q", want)
		}
	}
}

func TestDockCountsLooptenderLanesAndNoticesOneThatFailed(t *testing.T) {
	on := &clientControls{Enabled: true}
	recent := dockNow.Add(-time.Hour)
	weekend := dockNow.Add(-60 * time.Hour)
	old := dockNow.Add(-80 * time.Hour)
	future := dockNow.Add(48 * time.Hour)
	in := dockEvidence{controls: on}.input()
	in.Entry.ID, in.Entry.Loop = "loop_0123456789abcdef0123456789abcde1", "example-coordinator"
	in.Client.Snapshot.Loop = "example-coordinator"
	in.RunsKnown, in.Runs = true, runsLoop{Blocker: runsBlocker{Availability: blockerListed,
		Children: []runsChild{{Ref: "child:example1", Status: "active"}}}}
	in.NativeLanes = []nativelane.Lane{
		{ID: "docs", State: nativelane.Running},
		{ID: "tests", State: nativelane.Running},
		{ID: "lost", State: nativelane.Unknown},
		{ID: "usage", State: nativelane.Errored, ErrorClass: "unknown", SettledAt: &weekend},
		{ID: "skewed", State: nativelane.Errored, ErrorClass: "unknown", SettledAt: &future},
		{ID: "older", State: nativelane.Errored, ErrorClass: "unknown", SettledAt: &old},
		{ID: "done", State: nativelane.Settled, Outcome: "complete", SettledAt: &recent},
	}
	quiet := dockEvidence{controls: on}.input()
	quiet.RunsKnown = false
	quiet.NativeLanes = []nativelane.Lane{{ID: "done", State: nativelane.Settled, Outcome: "complete", SettledAt: &recent}, {ID: "older", State: nativelane.Errored, SettledAt: &old}}

	r := buildDockReport([]dockInput{in, quiet}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)
	l := dockLoopNamed(t, r, "example-coordinator")
	if l.LanesRunning != 3 || l.nativeLanes != 2 || !l.nativeUnsure || l.LanesFailed != "1 lane failed" {
		t.Fatalf("running %d, failed %q", l.LanesRunning, l.LanesFailed)
	}
	if q := dockLoopNamed(t, r, "example-loop"); q.LanesRunning != 0 || q.nativeUnsure || q.LanesFailed != "" {
		t.Fatalf("quiet loop: running %d, failed %q", q.LanesRunning, q.LanesFailed)
	}
	found := false
	for _, n := range r.Notices {
		found = found || n.Kind == noticeLane && n.Text == "example-coordinator has a failed lane."
	}
	if !found {
		t.Errorf("no failed-lane notice: %+v", r.Notices)
	}
	list := buildPanelList(r)
	for _, row := range list.Loops {
		if want := map[string]int{"example-coordinator": 3}[row.Name]; row.LanesRunning != want {
			t.Errorf("%s: lanesRunning %d, want %d", row.Name, row.LanesRunning, want)
		}
	}
	b, _ := json.Marshal(list)
	if !strings.Contains(string(b), `"lanesRunning":3`) || strings.Count(string(b), "lanesRunning") != 1 {
		t.Errorf("panel list: %s", b)
	}
	t.Run("read from lanes.json", dockReadsTheLoopsLanesRecord)
}

func dockReadsTheLoopsLanesRecord(t *testing.T) {
	dir, entry := clientFixture(t)
	if err := control.Save(entry.StateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		t.Fatal("fixture config")
	}
	r := &dockReader{directory: dir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: noDaemon}
	validated := map[string]*config.Config{entry.ID: cfg}
	if in := r.readLoop(context.Background(), dir, entry, []registry.Entry{entry}, validated, time.Now()); len(in.NativeLanes) != 0 {
		t.Fatalf("lanes without a record: %+v", in.NativeLanes)
	}
	if err := os.MkdirAll(nativelane.Dir(entry.StateDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nativelane.Dir(entry.StateDir), "lanes.json"), []byte(`{"version":1,"enabled":true,"maxActive":2,"maxPerDay":4,"lanes":[{"id":"docs","loop":"example-coordinator","route":"primary","adapter":"claude","backend":"headless","repo":"/example/repo","base":"main","branch":"lt/docs","worktree":"/example/worktree","spawnedAt":"2030-01-02T03:04:05Z","state":"running"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	in := r.readLoop(context.Background(), dir, entry, []registry.Entry{entry}, validated, time.Now())
	if len(in.NativeLanes) != 1 || in.NativeLanes[0].ID != "docs" || in.NativeLanes[0].State != nativelane.Running || in.NativeLanesUnread {
		t.Fatalf("the dock did not read lanes.json: %+v", in.NativeLanes)
	}
	if err := os.WriteFile(filepath.Join(nativelane.Dir(entry.StateDir), "lanes.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if in := r.readLoop(context.Background(), dir, entry, []registry.Entry{entry}, validated, time.Now()); !in.NativeLanesUnread || len(in.NativeLanes) != 0 {
		t.Fatalf("an unreadable lanes.json was read as no lanes: %+v", in.NativeLanes)
	}
}
