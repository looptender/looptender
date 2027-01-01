package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/cloud"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/remote"
	"github.com/looptender/looptender/internal/remote/remotetest"
)

var studioHistoryFields = []string{"lineage", "continuedIn", "migrationReview", "permissionHistory", "sessionpipeWake"}

type studioHistoryDoc struct {
	LaneDisk json.RawMessage              `json:"laneDisk"`
	Loops    []map[string]json.RawMessage `json:"loops"`
}

func (d studioHistoryDoc) loop(t *testing.T, key string) map[string]json.RawMessage {
	t.Helper()
	for _, l := range d.Loops {
		if string(l["key"]) == `"`+key+`"` {
			return l
		}
	}
	t.Fatalf("no loop %s", key)
	return nil
}

func studioHistoryDecode(t *testing.T, body []byte) studioHistoryDoc {
	t.Helper()
	var d studioHistoryDoc
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func studioHistoryServed(t *testing.T, r dockReport) studioHistoryDoc {
	t.Helper()
	body, err := json.Marshal(buildStudioSnapshot(r, "v0.5.0"))
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "snapshot", body)
	return studioHistoryDecode(t, body)
}

func studioHistoryInput(id, loop string, status func(*statusOut)) dockInput {
	in := dockEvidence{controls: &clientControls{Enabled: true}, status: status}.input()
	in.Entry.ID, in.Entry.Loop, in.Client.Snapshot.Loop = "loop_"+strings.Repeat("0", 31)+id, loop, loop
	return in
}

func studioHistoryInputs() []dockInput {
	at, until := dockNow.Add(-2*time.Hour), dockNow.Add(20*time.Minute)
	full := studioHistoryInput("1", "example-current", func(st *statusOut) {
		st.TargetSession = &sessionStatus{ID: "example-session-id", PermissionHistory: "permission_observed"}
		st.MigrationReview = &control.MigrationSummary{ID: "example-review-id", ObservedAt: at, Assignments: 8, Unfinished: 3, Dormant: 1, Unresolved: 1, DirectLanes: 5, AbsentAssignments: 2}
		st.SessionpipeWake = &sessionpipeWakeStatus{Since: dockNow.Add(-725 * time.Second), ForSeconds: 725, Text: sessionpipeWakeRunningText(dockNow.Add(-725*time.Second), 725*time.Second)}
	})
	full.Client.Snapshot.Lineage = &listLineage{Count: 2, From: dockKey("loop_" + strings.Repeat("0", 31) + "2")}
	earlier := studioHistoryInput("2", "example-earlier", nil)
	earlier.Client.Snapshot.Controls = &clientControls{Enabled: true, Paused: true}
	earlier.Client.Snapshot.Archived = &archiveView{At: at, Hold: "paused", Note: "example private note", ContinuedIn: &continuedRef{Loop: "example-current", Thread: "thr_example1", Key: dockKey(full.Entry.ID), At: &at}}
	held := studioHistoryInput("3", "example-held", func(st *statusOut) {
		st.TargetSession = &sessionStatus{PermissionHistory: "unavailable"}
		st.MigrationReviewError = "binding_changed"
		st.SessionpipeWake = &sessionpipeWakeStatus{Held: true, Outcome: "refused", Code: "ask_off", Until: &until, Text: sessionpipeWakeHeldText("refused", "ask_off", until)}
	})
	return []dockInput{full, earlier, held, studioHistoryInput("4", "example-plain", nil)}
}

func TestStudioServesLoopHistoryAsTheClassicPageDoes(t *testing.T) {
	inputs := studioHistoryInputs()
	for _, identifiers := range []bool{false, true} {
		report := buildDockReport(inputs, dockNow, 15*time.Second, 30*time.Minute, identifiers, true, 0, true)
		report.LaneDisk = &dockLaneDisk{UsedBytes: 12 << 30, ReclaimableBytes: 3 << 30, Used: "12.0 GiB", Reclaimable: "3.0 GiB", Loops: 2, MeasuredAt: dockNow.Add(-time.Hour)}
		raw, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		classic, served := studioHistoryDecode(t, raw), studioHistoryServed(t, report)
		if string(classic.LaneDisk) == "" || string(classic.LaneDisk) != string(served.LaneDisk) {
			t.Errorf("lane disk: classic %s, studio %s", classic.LaneDisk, served.LaneDisk)
		}
		key := func(i int) string { return dockKey(inputs[i].Entry.ID) }
		for _, c := range []struct {
			loop  int
			field string
		}{{0, "lineage"}, {0, "migrationReview"}, {0, "permissionHistory"}, {2, "migrationReview"}, {2, "permissionHistory"}} {
			want, got := classic.loop(t, key(c.loop))[c.field], served.loop(t, key(c.loop))[c.field]
			if len(want) == 0 || string(want) != string(got) {
				t.Errorf("identifiers %v, loop %d, %s: classic %s, studio %s", identifiers, c.loop, c.field, want, got)
			}
		}

		var archived archiveView
		var continued studioContinuedIn
		if json.Unmarshal(classic.loop(t, key(1))["archived"], &archived) != nil || json.Unmarshal(served.loop(t, key(1))["continuedIn"], &continued) != nil {
			t.Fatalf("no later loop: %s", served.loop(t, key(1))["continuedIn"])
		}
		if continued.Key != key(0) || continued.Key != archived.ContinuedIn.Key || continued.At == nil || !continued.At.Equal(*archived.ContinuedIn.At) {
			t.Errorf("later loop: classic %+v, studio %+v", archived.ContinuedIn, continued)
		}

		for _, loop := range []int{0, 2} {
			var page sessionpipeWakeStatus
			var wake studioSessionpipeWake
			if json.Unmarshal(classic.loop(t, key(loop))["sessionpipeWake"], &page) != nil || json.Unmarshal(served.loop(t, key(loop))["sessionpipeWake"], &wake) != nil {
				t.Fatalf("loop %d has no wake", loop)
			}
			if page.Held != wake.Held || page.Outcome != wake.Outcome || page.Code != wake.Code || !reflect.DeepEqual(page.Until, wake.Until) {
				t.Errorf("wake: classic %+v, studio %+v", page, wake)
			}
			if page.Held {
				if page.Text != wake.Text || wake.Since != nil || wake.ForSeconds != nil {
					t.Errorf("held wake: classic %+v, studio %+v", page, wake)
				}
				continue
			}
			if !wake.Since.Equal(page.Since) || *wake.ForSeconds != 720 || wake.Text != strings.Replace(page.Text, "(12m5s)", "(12m0s)", 1) {
				t.Errorf("running wake: classic %+v, studio %+v", page, wake)
			}
		}

		for i, absent := range map[int][]string{0: {"continuedIn"}, 1: {"lineage", "migrationReview", "permissionHistory", "sessionpipeWake"}, 2: {"lineage", "continuedIn"}, 3: studioHistoryFields} {
			for _, f := range absent {
				if v, ok := served.loop(t, key(i))[f]; ok {
					t.Errorf("loop %d has %s with nothing to say: %s", i, f, v)
				}
			}
		}
		for _, l := range served.Loops {
			for _, f := range studioHistoryFields {
				for _, private := range []string{"example-", "thr_", "loop_", "/"} {
					if strings.Contains(string(l[f]), private) {
						t.Errorf("%s carries %q: %s", f, private, l[f])
					}
				}
			}
		}
	}
	if d := studioHistoryServed(t, buildDockReport(inputs, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)); d.LaneDisk != nil {
		t.Errorf("lane disk without a pending request: %s", d.LaneDisk)
	}
}

func TestStudioMigrationReviewStates(t *testing.T) {
	for _, c := range []struct {
		name, want string
		in         dockInput
	}{
		{"none saved", "", studioHistoryInput("1", "example-loop", nil)},
		{"unreadable", "unavailable", studioHistoryInput("1", "example-loop", func(st *statusOut) { st.MigrationReviewError = "unavailable" })},
		{"another loop's", "binding_changed", studioHistoryInput("1", "example-loop", func(st *statusOut) { st.MigrationReviewError = "binding_changed" })},
		{"finished", "available", studioHistoryInput("1", "example-loop", func(st *statusOut) {
			st.MigrationReview = &control.MigrationSummary{ObservedAt: dockNow, Assignments: 2}
		})},
	} {
		l := studioHistoryServed(t, buildDockReport([]dockInput{c.in}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)).Loops[0]
		var m dockMigrationReview
		if raw, ok := l["migrationReview"]; ok != (c.want != "") || (ok && json.Unmarshal(raw, &m) != nil) || m.Availability != c.want || (m.Counts != nil) != (c.want == "available") {
			t.Errorf("%s: %s", c.name, l["migrationReview"])
		}
	}
}

func TestStudioWakeTextNamesOnlyKnownCodes(t *testing.T) {
	until := dockNow.Add(time.Hour)
	for code, want := range map[string]string{"": "", "ask_off": "ask_off", "usage": "usage", "no_daemon": "no_daemon", "other": "other", "thr_example1": "other", "/private/example": "other"} {
		w := studioSessionpipeWakeOf(&sessionpipeWakeStatus{Held: true, Outcome: "refused", Code: code, Until: &until, Text: sessionpipeWakeHeldText("refused", code, until)})
		if w.Code != want || (code != want && strings.Contains(w.Text, code)) || !strings.HasPrefix(w.Text, "last wake refused") {
			t.Errorf("code %q: %+v", code, w)
		}
	}
}

func TestStudioWakeChangesOnceAMinute(t *testing.T) {
	since := dockNow.Add(-10 * time.Minute)
	at := func(d time.Duration) studioSessionpipeWake {
		return *studioSessionpipeWakeOf(&sessionpipeWakeStatus{Since: since, ForSeconds: int64(d / time.Second)})
	}
	if a, b := at(601*time.Second), at(659*time.Second); !reflect.DeepEqual(a, b) {
		t.Errorf("a running wake differs within a minute, so every read would be a new event: %+v %+v", a, b)
	}
	if reflect.DeepEqual(at(601*time.Second), at(660*time.Second)) {
		t.Error("a running wake never ages")
	}
}

func studioHistorySuccession(t *testing.T, from registry.Entry, key string, cancelled bool, to registry.Entry) {
	t.Helper()
	at := dockNow.Add(-3 * time.Hour)
	s := control.Succession{From: control.LoopRef{Loop: from.Loop, Thread: "thr_example1", StateDir: from.StateDir, RegistryID: key, At: at}, Source: "declared", By: "example", DeclaredAt: at}
	if cancelled {
		s.CancelledAt, s.Cancelled = &at, "expired"
	}
	if err := control.SaveSuccession(to.StateDir, s); err != nil {
		t.Fatal(err)
	}
}

func studioHistoryCleanup(t *testing.T, dir string, e registry.Entry) {
	t.Helper()
	storage := filepath.Join(t.TempDir(), "example-storage")
	req := handoffRequest{ID: "hreq_" + strings.Repeat("0", 32), Kind: handoffKindLaneCleanup, Status: handoffStatusPending, CreatedAt: dockNow.Add(-time.Hour), ExpiresAt: dockNow.Add(time.Hour),
		Predecessor: handoffPredecessor{Loop: e.Loop, ConfigPath: e.ConfigPath, StateDir: e.StateDir, RegistryID: e.ID, ControlDigest: strings.Repeat("0", 64)},
		LaneCleanup: &laneCleanupSpec{ReadAt: dockNow.Add(-time.Hour), ThreadStorage: storage, UsedBytes: 5 << 30, ReclaimableBytes: 2 << 30, Worktrees: []laneCleanupWorktree{},
			Caches: []laneCleanupCache{{Thread: "thr_example2", Path: filepath.Join(storage, "thr_example2", "gocache"), Bytes: 2 << 30}}}}
	req.Digest = req.ComputeDigest()
	if err := addPendingHandoffRequest(dir, req, dockNow); err != nil {
		t.Fatal(err)
	}
}

func TestStudioServesLoopHistoryFromTheSavedRecords(t *testing.T) {
	w, d := newStudioWorld(t, "")
	d.panelDir = filepath.Join(t.TempDir(), "example-panel")
	if err := os.MkdirAll(d.panelDir, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	entry := map[string]registry.Entry{}
	for _, e := range f.Entries {
		entry[e.Loop] = e
	}
	earlier, current := entry["billing-api-migration"], entry["docs-site-refresh"]
	studioHistorySuccession(t, earlier, earlier.ID, false, current)
	at := dockNow.Add(-2 * time.Hour)
	if _, _, err := control.ArchiveLoopFor(earlier.StateDir, "", dockNow, nil, &control.LoopRef{Loop: current.Loop, Thread: "thr_example3", StateDir: current.StateDir, RegistryID: current.ID, At: at}); err != nil {
		t.Fatal(err)
	}
	gone := registry.Entry{Loop: "example-unlisted", ID: "loop_" + strings.Repeat("9", 32), StateDir: filepath.Join(t.TempDir(), "example-unlisted")}
	older := registry.Entry{Loop: "example-oldest", StateDir: filepath.Join(t.TempDir(), "example-oldest")}
	studioHistorySuccession(t, older, "", false, gone)
	studioHistorySuccession(t, gone, gone.ID, false, entry["mobile-onboarding"])
	studioHistorySuccession(t, entry["release-notes-bot"], entry["release-notes-bot"].ID, true, entry["search-indexer"])
	studioHistoryCleanup(t, d.panelDir, current)

	remoteRead := func() []byte {
		svc, err := remote.New(remote.Options{Dir: t.TempDir(), Settings: remote.Settings{Version: 1, Enabled: true, Transport: remote.TransportNode, Host: remoteTestHost, AllowedLogins: []string{"person@example.com"}}, CanPair: true})
		if err != nil {
			t.Fatal(err)
		}
		tr := &fakeRemoteTransport{login: "person@example.com"}
		rs, err := newRemoteServer(context.Background(), svc, tr, d.directory, d, dockDefaultRefresh, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		h := &remoteHarness{t: t, svc: svc, rs: rs, tr: tr, key: remotetest.New(t, remoteTestHost)}
		h.pairAndSignIn()
		for key, want := range map[string]string{dockKey(entry["mobile-onboarding"].ID): "a loop not listed here", dockKey(current.ID): "?loop=" + dockKey(earlier.ID)} {
			rec := h.do(http.MethodGet, "/studio/?loop="+key, nil, nil)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) || !strings.Contains(rec.Body.String(), "Lane disk") {
				t.Errorf("the remote page of loop %s: %d, without %q or the lane disk line", key, rec.Code, want)
			}
		}
		body, err := remoteStudioBackend{studioMemory: rs.studio.memory, api: rs.studio}.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	local := func(path string) []byte {
		rec := w.request(http.MethodGet, path, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		return rec.Body.Bytes()
	}
	read := w.dockPage(http.MethodGet, dockAPIPath, "", nil)
	if read.Code != http.StatusOK {
		t.Fatalf("dock read: %d", read.Code)
	}
	classic := studioHistoryDecode(t, read.Body.Bytes())
	if len(classic.LaneDisk) == 0 {
		t.Fatal("the classic page has no lane disk total, so this test compares nothing")
	}
	for name, body := range map[string][]byte{"default": local(studioSnapshotPath), "identifiers": local(studioSnapshotPath + "?identifiers=1"), "remote": remoteRead()} {
		studioValidateServed(t, "snapshot", body)
		served := studioHistoryDecode(t, body)
		if string(served.LaneDisk) != string(classic.LaneDisk) {
			t.Errorf("%s lane disk: classic %s, studio %s", name, classic.LaneDisk, served.LaneDisk)
		}
		for _, c := range []struct{ loop, field, want string }{
			{current.Loop, "lineage", `{"count":1,"from":"` + dockKey(earlier.ID) + `"}`},
			{earlier.Loop, "continuedIn", `{"key":"` + dockKey(current.ID) + `","at":"` + at.Format(time.RFC3339) + `"}`},
			{"mobile-onboarding", "lineage", `{"count":2,"from":"` + dockKey(gone.ID) + `"}`},
			{"search-indexer", "lineage", ""},
			{"search-indexer", "continuedIn", ""},
		} {
			key := dockKey(entry[c.loop].ID)
			if got := string(served.loop(t, key)[c.field]); got != c.want {
				t.Errorf("%s, %s %s = %s, want %s", name, c.loop, c.field, got, c.want)
			}
			if c.field == "lineage" && string(classic.loop(t, key)["lineage"]) != c.want {
				t.Errorf("classic %s lineage = %s, want %s", c.loop, classic.loop(t, key)["lineage"], c.want)
			}
		}
		for _, l := range served.Loops {
			if string(l["key"]) == `"`+dockKey(gone.ID)+`"` {
				t.Errorf("%s lists the unlisted loop", name)
			}
		}
		if strings.Contains(string(body), "example-unlisted") || strings.Contains(string(body), "example-oldest") || strings.Contains(string(body), "example-storage") {
			t.Errorf("%s names an unlisted loop or a path", name)
		}
	}
}

func TestStudioServesASavedSessionpipeWake(t *testing.T) {
	cfg, err := config.Load(registryConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Loop.Adapter = config.SessionpipeAdapter
	cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{Session: "claude-code:fictional-wake", EventsFile: filepath.Join(t.TempDir(), "events.jsonl"), Send: config.SessionpipeSendWakeOnly}}
	cfg.Loop.Progress.MinWakeInterval.Duration = time.Hour
	record, err := json.Marshal(map[string]any{"startedAt": dockNow.Add(-40 * time.Minute), "outcome": "refused", "code": "folder"})
	if err != nil {
		t.Fatal(err)
	}
	dockWrite(t, filepath.Join(cfg.Loop.StateDir, "targets", "primary", "sessionpipe-ask.json"), string(record))
	st, err := readStatus(t.Context(), cfg, dockNow, time.Hour, func(context.Context, string, string, bool) daemonStatus { return daemonStatus{State: "skipped"} })
	if err != nil {
		t.Fatal(err)
	}
	in := studioHistoryInput("1", "example-loop", nil)
	in.Status = &st
	l := studioHistoryServed(t, buildDockReport([]dockInput{in}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)).Loops[0]
	until := dockNow.Add(20 * time.Minute).UTC().Format(time.RFC3339)
	want := `{"text":"last wake refused: folder, next attempt after ` + until + ` or the session's next turn; nothing is sent until then. What to do: ` + sessionpipeWakeStep("refused", "folder") + `","held":true,"outcome":"refused","code":"folder","until":"` + until + `"}`
	if got := string(l["sessionpipeWake"]); got != want {
		t.Errorf("wake = %s, want %s", got, want)
	}
}

func TestAWakeNotSentToAChatThatIsNotListeningShowsWhatToType(t *testing.T) {
	dir := t.TempDir()
	target := config.Sessionpipe{Session: "claude-code:fictional-wake", Send: config.SessionpipeSendWakeOnly}
	dockWrite(t, filepath.Join(dir, "targets", "primary", "sessionpipe-ask.json"), `{"startedAt":"`+dockNow.Add(-time.Hour).Format(time.RFC3339)+`","outcome":"not_sent","code":"not_listening"}`)
	pw := pendingSessionpipeWake(dir, "primary", target, dockNow, time.Hour)
	if pw == nil || pw.Held || pw.Outcome != "not_sent" || !strings.Contains(pw.Text, "Run `sessionpipe wait` in the background and keep it running.") {
		t.Fatalf("status: %+v", pw)
	}
	if got := studioSessionpipeWakeOf(pw); got.Held || got.Outcome != "not_sent" || got.Code != "not_listening" || got.Since != nil || got.ForSeconds != nil || got.Text != pw.Text {
		t.Fatalf("Studio: %+v", got)
	}
	out := statusOut{ControlState: "enabled", Daemon: daemonStatus{State: "responsive"}, SessionpipeWake: pw}
	if got := statusNextStep(out); got != sessionpipe.StartListening {
		t.Fatalf("status's next step: %q", got)
	}
	var r doctorReport
	doctorSessionpipeWake(&r, "agent.primary.wake", dir, target, dockNow, time.Hour)
	if r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, pw.Text) {
		t.Fatalf("doctor: %+v", r.Checks)
	}
}

func TestCloudPayloadIsUnchangedByLoopHistory(t *testing.T) {
	report := buildDockReport(studioHistoryInputs(), dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)
	report.LaneDisk = &dockLaneDisk{UsedBytes: 2, ReclaimableBytes: 1, Used: "2 B", Reclaimable: "1 B", Loops: 1, MeasuredAt: dockNow}
	push := func(r dockReport, m cloud.Masking) string {
		t.Helper()
		raw, err := cloudSnapshotJSON(r)
		if err != nil {
			t.Fatal(err)
		}
		var snap cloud.Snapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatal(err)
		}
		p, err := cloud.Build(snap, cloud.Device{ID: "00000000-0000-4000-8000-000000000001", OS: "darwin", LoopSecret: []byte(strings.Repeat("k", 32))}, m, dockNow)
		if err != nil {
			t.Fatal(err)
		}
		body, err := cloud.Encode(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	plain := report
	plain.LaneDisk, plain.Loops = nil, append([]dockLoop{}, report.Loops...)
	for i := range plain.Loops {
		l := &plain.Loops[i]
		l.Lineage, l.MigrationReview, l.PermissionHistory, l.SessionpipeWake = nil, dockMigrationReview{}, "", nil
		if l.Archived != nil {
			l.Archived = &archiveView{At: l.Archived.At}
		}
	}
	for _, m := range []cloud.Masking{cloud.MaskCounts, cloud.MaskOrdinal, cloud.MaskNames} {
		if with, without := push(report, m), push(plain, m); with != without {
			t.Errorf("masking %s: the payload changes with loop history:\n%s\n%s", m, with, without)
		}
	}
}
