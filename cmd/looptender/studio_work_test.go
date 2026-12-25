package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
)

func writeStudioLanes(t *testing.T, stateDir string, lanes []nativelane.Lane) {
	t.Helper()
	dir := nativelane.Dir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(nativelane.File{Version: nativelane.Version, Enabled: true, MaxActive: 2, MaxPerDay: 6, Lanes: lanes})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lanes.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, l := range lanes {
		if err := os.MkdirAll(nativelane.LaneDir(stateDir, l.ID), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func writeStudioLaneFile(t *testing.T, stateDir, id, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(nativelane.LaneDir(stateDir, id), name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStudioWorkListsLanesAndReadsReportsOnRequest(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	root := t.TempDir()
	registryDir := dockScratch(t, root, dockNow)
	f, err := registry.Load(registryDir)
	if err != nil || len(f.Entries) < 2 {
		t.Fatalf("registry: %v", err)
	}
	entry := f.Entries[0]
	settled := dockNow.Add(-10 * time.Minute)
	writeStudioLanes(t, entry.StateDir, []nativelane.Lane{
		{ID: "docs-page", Loop: entry.Loop, Route: "claude-b", Adapter: "claude-code", Backend: nativelane.BackendHeadless,
			Repo: "/private/example/app", Base: "origin/main", Branch: "bb/docs-page-thr_example0001", Worktree: "/private/example/wt",
			SpawnedAt: dockNow.Add(-time.Hour), State: nativelane.Settled, Outcome: "complete", SettledAt: &settled},
		{ID: "flaky-test", Loop: entry.Loop, Route: "codex-a", Adapter: "codex", Backend: nativelane.BackendHeadless,
			Repo: "/private/example/app", Base: "origin/main", Branch: "lt/flaky-test", Worktree: "/private/example/wt2",
			SpawnedAt: dockNow.Add(-30 * time.Minute), State: nativelane.Errored, ErrorClass: "auth"},
	})
	writeStudioLaneFile(t, entry.StateDir, "docs-page", nativelane.PromptName, "Fictional brief for the docs page.\n")
	writeStudioLaneFile(t, entry.StateDir, "docs-page", nativelane.ReportName, "Opened a fictional pull request.\n")
	if err := os.Symlink(filepath.Join(root, "outside.md"), filepath.Join(nativelane.LaneDir(entry.StateDir, "flaky-test"), nativelane.ReportName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "outside.md"), []byte("outside the lane"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := dockKey(entry.ID)

	native := readStudioNativeLanes(registryDir)
	report := dockReport{Loops: []dockLoop{
		{Key: key, Name: entry.Loop, Lanes: dockLanes{Availability: "available", Lanes: []dockLane{{Number: 3, State: "working", Phrase: "Working", Title: "usage reading"}}}},
		{Key: "l000000000009", Name: "example-gone", Archived: &archiveView{}},
	}}
	work := buildStudioWork(report, native)
	if work.Availability != "available" || work.Usage != "not_reported" || work.PullRequests != "not_looked_up" || len(work.Items) != 1 {
		t.Fatalf("work: %+v", work)
	}
	lanes := work.Items[0].Lanes
	if work.Items[0].Loop != key || len(lanes) != 3 {
		t.Fatalf("lanes: %+v", work.Items[0])
	}
	if d := lanes[0]; d.Kind != "native" || d.Harness != "claude-code" ||
		d.State != "settled" || d.Phrase != "Settled" || d.Outcome != "complete" || d.SettledAt == nil || d.StartedAt == nil {
		t.Errorf("native lane: %+v", d)
	}
	if e := lanes[1]; e.State != "error" || e.Phrase != "Error" || e.ErrorClass != "auth" || e.SettledAt != nil {
		t.Errorf("errored lane: %+v", e)
	}
	if c := lanes[2]; c.Kind != "bb" || c.ID != "bb-3" || c.Name != "usage reading" || c.Harness != "bb" {
		t.Errorf("BB child: %+v", c)
	}
	body, _ := json.Marshal(work)
	for _, bad := range []string{"/private", "Fictional brief", "fictional pull request", "worktree", "thr_", "claude-b", "codex-a", "docs-page-thr", "origin/main", `"app"`} {
		if strings.Contains(string(body), bad) {
			t.Errorf("work section carries %q: %s", bad, body)
		}
	}
	if unread := buildStudioWork(report, studioNativeLanes{}); unread.Availability != "unavailable" || len(unread.Items[0].Lanes) != 1 {
		t.Errorf("unread lane records: %+v", unread)
	}

	reader := newStudioWorkReader(registryDir, func() time.Time { return dockNow })
	raw, err := reader.Lane(key, "docs-page", false)
	if err != nil {
		t.Fatal(err)
	}
	var doc studioLaneDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 2 || doc.Brief.State != "available" || !strings.HasPrefix(doc.Brief.Digest, "sha256:") || doc.Brief.File != "prompt.md" ||
		doc.Report.State != "available" || doc.Report.Digest != "" || strings.Contains(string(raw), "Fictional brief") ||
		strings.Contains(string(raw), "thr_") || strings.Contains(string(raw), "claude-b") {
		t.Errorf("lane document: %s", raw)
	}
	raw, err = reader.Report(key, "docs-page")
	var rep studioLaneReport
	if err != nil || json.Unmarshal(raw, &rep) != nil || rep.Text != "Opened a fictional pull request.\n" || rep.Truncated || rep.File != "report.md" {
		t.Errorf("report: %v %s", err, raw)
	}
	raw, _ = reader.Lane(key, "flaky-test", false)
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Brief.State != "missing" || doc.Report.State != "unreadable" {
		t.Errorf("a symlinked report is not read: %s", raw)
	}
	if _, err := reader.Report(key, "flaky-test"); err != errStudioReportUnread {
		t.Errorf("symlinked report: %v", err)
	}
	writeStudioLaneFile(t, entry.StateDir, "docs-page", nativelane.ReportName, strings.Repeat("é", studioReportMax))
	raw, _ = reader.Report(key, "docs-page")
	if json.Unmarshal(raw, &rep) != nil || !rep.Truncated || len(rep.Text) > studioReportMax || strings.ContainsRune(rep.Text, '�') {
		t.Errorf("long report: truncated=%v len=%d", rep.Truncated, len(rep.Text))
	}
	for _, c := range []struct{ key, id string }{{key, "missing"}, {key, "../docs-page"}, {key, ".hidden"}, {"l000000000009", "docs-page"}, {"../x", "docs-page"}} {
		if _, err := reader.Lane(c.key, c.id, false); err != errStudioNoLane {
			t.Errorf("%s/%s: %v", c.key, c.id, err)
		}
	}
	for _, rest := range []string{"api/v2/work/" + key + "/lanes/docs-page/brief", "api/v2/work/" + key, "api/v2/work/" + key + "/lanes/docs-page/report/x"} {
		if _, handled, err := reader.serve(rest); !handled || err == nil {
			t.Errorf("%s: handled=%v err=%v", rest, handled, err)
		}
	}
	if _, handled, _ := reader.serve("api/v2/snapshot"); handled {
		t.Error("work handled another path")
	}
}

func TestStudioWorkLocalIdentifiersAndRedaction(t *testing.T) {
	key := "l000000000001"
	native := studioNativeLanes{
		read: true,
		byLoop: map[string][]nativelane.Lane{
			key: {{
				ID:        "docs-page",
				Loop:      "example-loop",
				Route:     "claude-b",
				Adapter:   "claude-code",
				Backend:   nativelane.BackendHeadless,
				SpawnedAt: dockNow.Add(-time.Hour),
				State:     nativelane.Running,
			}},
		},
	}
	lanes := []dockLane{
		{Number: 1, State: "working", Phrase: "Working", Title: "Fix quota bucket"},
		{Number: 2, State: "working", Phrase: "Working", Loop: "example-child-loop"},
	}

	localWork := buildStudioWork(dockReport{
		Identifiers: true,
		Loops:       []dockLoop{{Key: key, Name: "example-loop", Lanes: dockLanes{Availability: "available", Lanes: lanes}}},
	}, native)
	if len(localWork.Items) != 1 || len(localWork.Items[0].Lanes) != 3 {
		t.Fatalf("local work: %+v", localWork)
	}
	if localWork.Items[0].Lanes[0].OrganizeKey != "" {
		t.Fatal("native lane has a BB display key")
	}
	if got := localWork.Items[0].Lanes[0].Route; got != "claude-b" {
		t.Errorf("local native route=%q, want claude-b", got)
	}
	if got := localWork.Items[0].Lanes[1].Name; got != "Fix quota bucket" {
		t.Errorf("local child 1 name=%q, want Fix quota bucket", got)
	}
	if got := localWork.Items[0].Lanes[2].Name; got != "example-child-loop" {
		t.Errorf("local child 2 name=%q, want example-child-loop", got)
	}

	redactedLanes := []dockLane{
		{Number: 1, State: "working", Phrase: "Working"},
		{Number: 2, State: "working", Phrase: "Working", Loop: "example-child-loop"},
	}
	redactedWork := buildStudioWork(dockReport{
		Identifiers: false,
		Loops:       []dockLoop{{Key: key, Name: "example-loop", Lanes: dockLanes{Availability: "available", Lanes: redactedLanes}}},
	}, native)
	if got := redactedWork.Items[0].Lanes[0].Route; got != "" {
		t.Errorf("redacted native route=%q, want empty", got)
	}
	if got := redactedWork.Items[0].Lanes[1].Name; got != "Lane 1" {
		t.Errorf("redacted child 1 name=%q, want Lane 1", got)
	}
	if got := redactedWork.Items[0].Lanes[2].Name; got != "Lane 2" {
		t.Errorf("redacted child 2 name=%q, want Lane 2", got)
	}
	body, _ := json.Marshal(redactedWork)
	for _, bad := range []string{"claude-b", "example-child-loop"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("redacted work leaked %q: %s", bad, body)
		}
	}
}

func TestStudioWorkOrdersByRecencyAndMarksQuietAndStaleLanes(t *testing.T) {
	at := func(d time.Duration) *time.Time { v := dockNow.Add(-d); return &v }
	listed := at(30 * time.Hour)
	report := dockReport{ReadAt: dockNow, Loops: []dockLoop{
		{Key: "l000000000001", Name: "example-old-live", State: "supervising", ActivityAt: at(3 * time.Hour)},
		{Key: "l000000000002", Name: "example-paused", State: "paused", ActivityAt: at(time.Minute),
			Children: dockChildren{CheckedAt: listed},
			Lanes:    dockLanes{Availability: "before_hold", Lanes: []dockLane{{Number: 1, State: "failed", Phrase: "Had failed"}}}},
		{Key: "l000000000003", Name: "example-new-live", State: "waiting_for_you", ActivityAt: at(time.Minute)},
		{Key: "l000000000004", Name: "example-predecessor", State: "paused", ActivityAt: at(48 * time.Hour)},
		{Key: "l000000000005", Name: "example-successor", State: "supervising", Lineage: &listLineage{Count: 1, From: "l000000000004"}},
		{Key: "l000000000008", Name: "example-never-active", State: "off"},
		{Key: "l000000000009", Name: "example-waiting-long", State: "waiting_for_you", ActivityAt: at(40 * time.Hour)},
		{Key: "l000000000006", Name: "example-superseded", State: "off", Hold: dockHoldState{State: "superseded"}, ActivityAt: at(time.Minute)},
		{Key: "l000000000007", Name: "example-quiet-live", State: "supervising", ActivityAt: at(25 * time.Hour),
			Children: dockChildren{CheckedAt: at(time.Minute)},
			Lanes:    dockLanes{Availability: "current", Lanes: []dockLane{{Number: 1, State: "working", Phrase: "Working"}}}},
	}, NeedsYou: []dockNeed{{Key: "l000000000009"}}}
	settled := dockNow.Add(-30 * time.Hour)
	work := buildStudioWork(report, studioNativeLanes{read: true, byLoop: map[string][]nativelane.Lane{"l000000000007": {
		{ID: "flaky-test", State: nativelane.Errored, ErrorClass: "auth", SpawnedAt: dockNow.Add(-31 * time.Hour), SettledAt: &settled},
	}}})
	if work.QuietAfterSeconds != 86400 {
		t.Errorf("quietAfterSeconds=%d", work.QuietAfterSeconds)
	}
	want := []struct {
		key, group string
		quiet      bool
	}{
		{"l000000000003", "live", false},
		{"l000000000001", "live", false},
		{"l000000000007", "live", true},
		{"l000000000009", "live", false},
		{"l000000000005", "live", false},
		{"l000000000002", "paused", false},
		{"l000000000008", "paused", true},
		{"l000000000006", "handed_off", false},
		{"l000000000004", "handed_off", true},
	}
	if len(work.Items) != len(want) {
		t.Fatalf("items: %+v", work.Items)
	}
	for i, w := range want {
		it := work.Items[i]
		if it.Loop != w.key || it.Group != w.group || it.GroupLabel != studioGroupLabels[w.group] || it.Quiet != w.quiet {
			t.Errorf("item %d: got %s %s %q quiet=%v, want %+v", i, it.Loop, it.Group, it.GroupLabel, it.Quiet, w)
		}
	}
	paused := work.Items[5].Lanes[0]
	if !paused.Stale || !paused.Quiet || paused.LastBasis != "listed" || paused.LastAt == nil || !paused.LastAt.Equal(*listed) ||
		!strings.Contains(paused.Reason, "before this loop was held") {
		t.Errorf("stale lane: %+v", paused)
	}
	if failed := work.Items[2].Lanes[0]; failed.Quiet || failed.State != nativelane.Errored {
		t.Errorf("a failed lane on a current list is quiet: %+v", failed)
	}
	current := work.Items[2].Lanes[1]
	if current.Stale || current.Quiet || current.LastBasis != "listed" || current.Reason != "" {
		t.Errorf("current lane: %+v", current)
	}
}

func TestStudioChildLaneIsNamedByItsTitle(t *testing.T) {
	cases := []struct {
		name        string
		lane        dockLane
		identifiers bool
		want        string
	}{
		{"title", dockLane{Number: 1, Title: "Fix quota bucket"}, true, "Fix quota bucket"},
		{"a title the caller passes is used as given; redaction happens before this", dockLane{Number: 1, Title: "Fix quota bucket"}, false, "Fix quota bucket"},
		{"loop name without a title", dockLane{Number: 2, Loop: "example-child-loop"}, true, "example-child-loop"},
		{"redacted without a title", dockLane{Number: 3, Loop: "example-child-loop"}, false, "Lane 3"},
		{"nothing to name it by", dockLane{Number: 4}, true, "Lane 4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := studioChildLane(tc.lane, tc.identifiers)
			if got.Name != tc.want {
				t.Errorf("name = %q, want %q", got.Name, tc.want)
			}
			if got.ID != "bb-"+strconv.Itoa(tc.lane.Number) {
				t.Errorf("id = %q, want the lane number", got.ID)
			}
		})
	}
}

func TestStudioWorkOrganizeKeyFollowsChild(t *testing.T) {
	const loop = "l000000000001"
	const child = "0123456789abcdef01234567"
	const other = "abcdef0123456789abcdef01"
	const hidden = "bb-50800c04cb9fd8249a5a4192"
	rows := func(key, availability string, children ...runsChild) []studioWorkLane {
		r := runsLoop{Blocker: runsBlocker{Availability: availability, Children: children}}
		lanes := dockLaneList(r, true, true, true, nil, dockNow)
		for i := range lanes.Lanes {
			lanes.Lanes[i].Title = "Review"
			if availability == blockerBeforeHold {
				lanes.Lanes[i].Title = "Revised"
			}
		}
		report := dockReport{Identifiers: true, Loops: []dockLoop{{Key: key, Lanes: lanes}}}
		return buildStudioWork(report, studioNativeLanes{}).Items[0].Lanes
	}
	a := runsChild{Ref: "child:" + child, Status: "error"}
	b := runsChild{Ref: "child:" + other, Status: "error"}
	first := rows(loop, blockerListed, a)
	if first[0].ID != "bb-1" || first[0].OrganizeKey != hidden || first[0].State != "failed" {
		t.Fatalf("first listing: %+v", first)
	}
	inserted := rows(loop, blockerListed, b, a)
	replacement := inserted[0].OrganizeKey
	if inserted[1].OrganizeKey != hidden || inserted[1].ID != "bb-2" || replacement == "" || replacement == hidden {
		t.Fatalf("insertion: %+v", inserted)
	}
	reordered := rows(loop, blockerListed, a, b)
	if reordered[0].OrganizeKey != hidden || reordered[1].OrganizeKey != replacement {
		t.Fatalf("reorder: %+v", reordered)
	}
	a.Status = "active"
	changed := rows(loop, blockerBeforeHold, a, b)
	if changed[0].OrganizeKey != replacement || changed[1].OrganizeKey != hidden || !changed[1].Stale || changed[1].State != "working" || changed[1].Name != "Revised" {
		t.Fatalf("changed listing: %+v", changed)
	}
	if got := rows(loop, blockerListed, b)[0]; got.ID != "bb-1" || got.OrganizeKey != replacement {
		t.Fatalf("replacement: %+v", got)
	}
	if got := rows("l000000000002", blockerListed, a)[0].OrganizeKey; got == hidden || got == "" {
		t.Fatalf("other loop: %q", got)
	}
}

func TestStudioWorkOmitsUnsafeOrganizeKeys(t *testing.T) {
	const child = "0123456789abcdef01234567"
	for _, tc := range []struct {
		loop        string
		identifiers bool
		keys        []string
	}{
		{"l000000000001", false, []string{child}},
		{"", true, []string{child}},
		{"not-a-loop", true, []string{child}},
		{"l000000000001", true, []string{child, child, "", "thr_example", strings.ToUpper(child), child[:23], child + "0", "child:" + child}},
	} {
		l := dockLoop{Key: tc.loop}
		for i, key := range tc.keys {
			l.Lanes.Lanes = append(l.Lanes.Lanes, dockLane{Number: i + 1, Key: key})
		}
		work := buildStudioWork(dockReport{Identifiers: tc.identifiers, Loops: []dockLoop{l}}, studioNativeLanes{})
		body, err := json.Marshal(work)
		if err != nil || strings.Contains(string(body), "organizeKey") || strings.Contains(string(body), child) || strings.Contains(string(body), "thr_example") {
			t.Fatalf("unsafe work: %s, %v", body, err)
		}
		for i, row := range work.Items[0].Lanes {
			n := strconv.Itoa(i + 1)
			if row.ID != "bb-"+n || row.Name != "Lane "+n {
				t.Fatalf("fallback: %+v", row)
			}
		}
	}
}
