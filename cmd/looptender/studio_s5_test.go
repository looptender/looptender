package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/testpath"
)

func TestStudioS5LoopDetailFieldsAndRedaction(t *testing.T) {
	now := dockNow
	used, max := int64(12), int64(50)
	handoffUsed, handoffMax := int64(1), int64(3)
	ctxUsed, ctxMax := int64(180000), int64(250000)
	switched := now.Add(-10 * time.Minute)
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	actualHome, _ := os.UserHomeDir()
	repoPrimary := filepath.Join(actualHome, "work", "example-api")
	repoSecondary := testpath.Abs("/fictional/second-repo")

	mkReport := func(identifiers bool) dockReport {
		return dockReport{
			ReadAt:      now,
			Complete:    true,
			Identifiers: identifiers,
			Loops: []dockLoop{
				{
					Key:        "l000000000001",
					Name:       "example-api",
					State:      "supervising",
					Phrase:     "Supervising",
					Detail:     "Running checks.",
					Supervisor: "answering",
					Provider:   "claude-code",
					Model:      "claude-opus-5-5",
					Can:        []string{"pause", "stop", "archive"},
					Limits: []dockLimit{
						{Label: "Messages sent", Phrase: "12 of 50", Used: &used, Max: &max},
						{Label: "New conversations created", Phrase: "1 of 3", Used: &handoffUsed, Max: &handoffMax},
						{Label: "Time without Git progress", Phrase: "Unknown (limit 2h)", Unknown: true},
						{Label: "", Phrase: "None set"},
					},
					contextLimit: &studioLoopLimit{
						Label:   "Context handoff threshold",
						Phrase:  "180k of 250k tokens",
						Used:    &ctxUsed,
						Max:     &ctxMax,
						Reached: false,
					},
					BuildFreshness: &buildFreshness{
						State:         "behind",
						Text:          "Running an older build",
						Detail:        "Restart the supervisor to pick up v0.5.0.",
						Command:       "launchctl kickstart -k gui/501/com.example.private",
						commandPublic: "looptender service restart",
						Running:       "v0.4.0",
						Installed:     "v0.5.0",
						SwitchedAt:    &switched,
					},
					Assignments: dockAssignments{
						AssignmentSummary: control.AssignmentSummary{
							Availability: "available",
							Coverage:     "observed_direct_children",
							Revision:     3,
							ObservedAt:   &now,
							RecordedAt:   &now,
							Counts:       &control.AssignmentCounts{Assignments: 2, Unknown: 1, Unfinished: 1},
						},
						Text: "1 assignment needs reconciliation",
					},
					Lanes: dockLanes{
						Availability: "available",
						Lanes:        []dockLane{{Number: 1, State: "working", Phrase: "Working", Title: "private-lane-title"}},
					},
					repositories: []string{repoPrimary, repoSecondary},
					repoSlug:     "example-org/example-api",
				},
				{
					Key:      "l000000000002",
					Name:     "example-archived",
					State:    "archived",
					Phrase:   "Archived",
					Can:      []string{"unarchive"},
					Archived: &archiveView{At: now},
					repoSlug: "../bad/slug",
				},
			},
		}
	}

	redacted := buildStudioSnapshot(mkReport(false), "v0.5.0")
	l0 := redacted.Loops[0]
	if len(l0.Limits) != 4 {
		t.Fatalf("expected 4 limits (excluding empty-label None set), got %+v", l0.Limits)
	}
	if l0.Limits[0].Label != "Messages sent" || l0.Limits[0].Used == nil || *l0.Limits[0].Used != 12 || l0.Limits[0].Max == nil || *l0.Limits[0].Max != 50 {
		t.Errorf("messages limit: %+v", l0.Limits[0])
	}
	if l0.Limits[1].Label != "New conversations created" || l0.Limits[1].Used == nil || *l0.Limits[1].Used != 1 {
		t.Errorf("handoff limit: %+v", l0.Limits[1])
	}
	if l0.Limits[2].Label != "Time without Git progress" || !l0.Limits[2].Unknown || l0.Limits[2].Used != nil {
		t.Errorf("unknown limit must stay unknown without zero: %+v", l0.Limits[2])
	}
	if l0.Limits[3].Label != "Context handoff threshold" || l0.Limits[3].Max == nil || *l0.Limits[3].Max != 250000 {
		t.Errorf("context limit: %+v", l0.Limits[3])
	}
	if l0.BuildFreshness == nil || l0.BuildFreshness.State != "behind" || l0.BuildFreshness.Running != "v0.4.0" || l0.BuildFreshness.Installed != "v0.5.0" || l0.BuildFreshness.SwitchedAt == nil {
		t.Errorf("buildFreshness: %+v", l0.BuildFreshness)
	}
	if l0.Assignments == nil || l0.Assignments.Availability != "available" || l0.Assignments.Revision != 3 || l0.Assignments.Counts == nil || l0.Assignments.Counts.Assignments != 2 || l0.Assignments.Counts.Unknown != 1 {
		t.Errorf("assignments: %+v", l0.Assignments)
	}
	if l0.Ignored || l0.Archived {
		t.Errorf("active loop should not be ignored/archived: %+v", l0)
	}
	if strings.Join(l0.Can, ",") != "pause,stop" {
		t.Errorf("active loop can must stay within schema-2 actions: %v", l0.Can)
	}
	if l0.Repository != nil {
		t.Errorf("redacted snapshot must withhold repository: %+v", l0.Repository)
	}
	l1 := redacted.Loops[1]
	if !l1.Archived || !l1.Ignored {
		t.Errorf("archived loop should set ignored=true and archived=true: %+v", l1)
	}
	if len(l1.Can) != 0 {
		t.Errorf("archived loop can must stay within schema-2 actions: %v", l1.Can)
	}
	if l1.Assignments != nil {
		t.Errorf("empty assignments should be omitted: %+v", l1.Assignments)
	}
	redactedJSON, _ := json.Marshal(redacted)
	for _, leak := range []string{"example-org/example-api", "second-repo", "com.example.private", "launchctl", "repository"} {
		if strings.Contains(string(redactedJSON), leak) {
			t.Errorf("redacted snapshot leaked %q: %s", leak, redactedJSON)
		}
	}

	identified := buildStudioSnapshot(mkReport(true), "v0.5.0")
	repo := identified.Loops[0].Repository
	if repo == nil {
		t.Fatalf("identified snapshot missing repository")
	}
	wantPrimary := studioHomePath(repoPrimary, actualHome)
	if repo.Path != wantPrimary || len(repo.Paths) != 2 || repo.Paths[1] != repoSecondary || repo.URL != "https://github.com/example-org/example-api" {
		t.Errorf("identified repository: %+v (want primary %q)", repo, wantPrimary)
	}
	if identified.Loops[1].Repository != nil {
		t.Errorf("invalid repo slug must not produce repository URL: %+v", identified.Loops[1].Repository)
	}

	if got := studioLoopReposOf(&config.Config{Loop: config.Loop{Agent: config.Agent{Codex: &config.Codex{Workdir: testpath.Abs("/fictional/codex-work")}}}}); len(got) != 1 || got[0] != testpath.Abs("/fictional/codex-work") {
		t.Errorf("fallback workdir repo: %v", got)
	}
}

func TestStudioS5BulkPauseAllAndStopAllLocal(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Form == "" {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	if rec := w.request(http.MethodPost, studioLoopsPrefix+"all/prepare", `{"action":"resume"}`, withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Errorf("unsupported bulk action resume: got %d, want 400", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+"all/prepare", `{"action":"ignore"}`, withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Errorf("unsupported bulk action ignore: got %d, want 400", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+"all/prepare", `{"action":"pause"}`, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Errorf("wrong CSRF on pause all: got %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+"all/prepare", `{"action":"pause"}`, nil); rec.Code != http.StatusForbidden {
		t.Errorf("missing CSRF on pause all: got %d, want 403", rec.Code)
	}

	rec = w.request(http.MethodPost, studioLoopsPrefix+"all/prepare", `{"action":"pause"}`, withForm(info.Form))
	var prep panelChangeReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &prep) != nil || prep.Preview == nil || prep.Preview.Key != "all" || prep.Preview.Action != "pause" || prep.Preview.Form == "" {
		t.Fatalf("pause-all prepare: %d %s", rec.Code, rec.Body)
	}
	rec = w.request(http.MethodPost, studioLoopsPrefix+"all/confirm", `{"action":"pause"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("pause-all confirm: %d %s", rec.Code, rec.Body)
	}

	rec = w.request(http.MethodPost, studioLoopsPrefix+"all/confirm", `{"action":"pause"}`, withForm(prep.Preview.Form))
	var replay panelChangeReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &replay) != nil || replay.Result == nil || replay.Result.Outcome != "review_again" {
		t.Fatalf("pause-all replay must return review_again: %d %s", rec.Code, rec.Body)
	}

	rec = w.request(http.MethodPost, studioLoopsPrefix+"all/prepare", `{"action":"stop"}`, withForm(info.Form))
	prep = panelChangeReply{}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &prep) != nil || prep.Preview == nil || prep.Preview.Key != "all" || prep.Preview.Action != "stop" || prep.Preview.Form == "" {
		t.Fatalf("stop-all prepare: %d %s", rec.Code, rec.Body)
	}
	rec = w.request(http.MethodPost, studioLoopsPrefix+"all/confirm", `{"action":"stop"}`, withForm(prep.Preview.Form))
	conf = panelChangeReply{}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("stop-all confirm: %d %s", rec.Code, rec.Body)
	}

	w.h.changes = nil
	if rec := w.request(http.MethodPost, studioLoopsPrefix+"all/prepare", `{"action":"pause"}`, withForm(info.Form)); rec.Code != http.StatusForbidden {
		t.Errorf("read-only panel must refuse pause-all: got %d, want 403", rec.Code)
	}
}

func TestStudioS5IgnoreAndUnignoreLocal(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	personSession, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	wPerson := w
	wPerson.session = personSession

	rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var nonPersonInfo studioInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &nonPersonInfo) != nil {
		t.Fatalf("non-person info: %d %s", rec.Code, rec.Body)
	}
	rec = wPerson.request(http.MethodGet, studioAPIPrefix, "", nil)
	var personInfo studioInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &personInfo) != nil || !personInfo.Person || personInfo.Form == "" {
		t.Fatalf("person info: %d %s", rec.Code, rec.Body)
	}

	rec = wPerson.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) == 0 {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
	key := snap.Loops[0].Key
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	for _, action := range []string{"ignore", "unignore", "archive", "unarchive"} {
		for _, step := range []string{"prepare", "confirm"} {
			rec := wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/"+step, `{"action":"`+action+`"}`, withForm(personInfo.Form))
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "--allow-changes") {
				t.Errorf("controls-only %s %s must be 403 with --allow-changes reason: got %d %s", action, step, rec.Code, rec.Body)
			}
		}
	}

	wPerson.h.changes.controlsOnly = false

	wPerson.h.changes.caller = "thr_example_owner"
	for _, step := range []string{"prepare", "confirm"} {
		if rec := wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/"+step, `{"action":"ignore"}`, withForm(personInfo.Form)); rec.Code != http.StatusForbidden {
			t.Errorf("BB-thread panel ignore %s must be 403: got %d %s", step, rec.Code, rec.Body)
		}
	}
	wPerson.h.changes.caller = ""

	wPerson.h.changes.supervised = true
	for _, step := range []string{"prepare", "confirm"} {
		if rec := wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/"+step, `{"action":"archive"}`, withForm(personInfo.Form)); rec.Code != http.StatusForbidden {
			t.Errorf("supervised-loop panel archive %s must be 403: got %d %s", step, rec.Code, rec.Body)
		}
	}
	wPerson.h.changes.supervised = false

	wPerson.h.state.filesServed = true
	for _, step := range []string{"prepare", "confirm"} {
		if rec := wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/"+step, `{"action":"ignore"}`, withForm(personInfo.Form)); rec.Code != http.StatusForbidden {
			t.Errorf("--studio-dir panel ignore %s must be 403: got %d %s", step, rec.Code, rec.Body)
		}
	}
	wPerson.h.state.filesServed = false

	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"ignore"}`, withForm(nonPersonInfo.Form)); rec.Code != http.StatusForbidden {
		t.Errorf("non-person ignore must be 403: got %d %s", rec.Code, rec.Body)
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"archive"}`, withForm(nonPersonInfo.Form)); rec.Code != http.StatusForbidden {
		t.Errorf("non-person archive must be 403: got %d %s", rec.Code, rec.Body)
	}
	if rec := wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"ignore"}`, withForm("bad-csrf")); rec.Code != http.StatusForbidden {
		t.Errorf("wrong CSRF on ignore must be 403: got %d", rec.Code)
	}
	if rec := wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"ignore","extra":true}`, withForm(personInfo.Form)); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field on ignore must be 400: got %d", rec.Code)
	}

	rec = wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"ignore"}`, withForm(personInfo.Form))
	var prep panelChangeReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &prep) != nil || prep.Preview == nil || prep.Preview.Form == "" || prep.SchemaVersion != studioSchemaVersion {
		t.Fatalf("ignore prepare: %d %s", rec.Code, rec.Body)
	}
	rec = wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/confirm", `{"action":"ignore"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" || conf.SchemaVersion != studioSchemaVersion {
		t.Fatalf("ignore confirm: %d %s", rec.Code, rec.Body)
	}

	wPerson.h.studio.mu.Lock()
	wPerson.h.studio.cache = nil
	wPerson.h.studio.mu.Unlock()
	rec = wPerson.request(http.MethodGet, studioSnapshotPath, "", nil)
	snap = studioSnapshot{}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot after ignore: %d %s", rec.Code, rec.Body)
	}
	var found *studioLoop
	for i := range snap.Loops {
		if snap.Loops[i].Key == key {
			found = &snap.Loops[i]
			break
		}
	}
	if found == nil || !found.Archived || !found.Ignored {
		t.Fatalf("loop after ignore must have archived=true and ignored=true: %+v", found)
	}

	rec = wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"unignore"}`, withForm(personInfo.Form))
	prep = panelChangeReply{}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &prep) != nil || prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("unignore prepare: %d %s", rec.Code, rec.Body)
	}
	rec = wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/confirm", `{"action":"unignore"}`, withForm(prep.Preview.Form))
	conf = panelChangeReply{}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("unignore confirm: %d %s", rec.Code, rec.Body)
	}

	wPerson.h.studio.mu.Lock()
	wPerson.h.studio.cache = nil
	wPerson.h.studio.mu.Unlock()
	rec = wPerson.request(http.MethodGet, studioSnapshotPath, "", nil)
	snap = studioSnapshot{}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot after unignore: %d %s", rec.Code, rec.Body)
	}
	found = nil
	for i := range snap.Loops {
		if snap.Loops[i].Key == key {
			found = &snap.Loops[i]
			break
		}
	}
	if found == nil || found.Archived || found.Ignored {
		t.Fatalf("loop after unignore must have archived=false and ignored=false: %+v", found)
	}

	wPerson.h.changes = nil
	if rec := wPerson.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"ignore"}`, withForm(personInfo.Form)); rec.Code != http.StatusForbidden {
		t.Errorf("read-only panel ignore must be 403: got %d %s", rec.Code, rec.Body)
	}
}

func TestStudioS5BulkAndRedactionRemote(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()

	var groupApplied []string
	h.rs.reviewGroup = func(_ context.Context, action string, now time.Time) (panelGroupReviewed, *panelResult) {
		p := panelPreview{Action: action, Key: panelGroupKey, Title: action + " all?", Confirm: action + " 2 loops", ExpiresAt: now.Add(panelHoldFormTTL)}
		return panelGroupReviewed{
			preview: p,
			items: []panelGroupItem{
				{Key: "l000000000001", Name: "alpha", Fits: true, digest: "d1"},
				{Key: "l000000000002", Name: "beta", Fits: true, digest: "d2"},
			},
		}, nil
	}
	h.rs.applyGroup = func(_ context.Context, action string, targets []panelGroupTarget, _ map[string]string, lanes bool) panelGroupResult {
		groupApplied = append(groupApplied, action)
		return panelGroupResult{Outcome: "done", Text: action + " done"}
	}

	for _, prefix := range []string{"/api/v2/loops/", "/api/loops/"} {
		w := h.do(http.MethodPost, prefix+"all/prepare", map[string]string{"action": "pause"}, nil)
		var prep remotePrepareReply
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &prep) != nil || prep.Preview == nil || prep.Form == "" || prep.Passkey {
			t.Fatalf("remote %s pause-all prepare: %d %s", prefix, w.Code, w.Body.String())
		}
		if w := h.do(http.MethodPost, prefix+"all/confirm", map[string]any{"action": "pause", "form": prep.Form, "lanes": true}, nil); w.Code != http.StatusBadRequest {
			t.Errorf("remote pause-all with lanes=true must be 400: got %d", w.Code)
		}
		if w := h.do(http.MethodPost, prefix+"all/confirm", map[string]string{"action": "pause", "form": prep.Form}, map[string]string{remoteFormHeader: ""}); w.Code != http.StatusForbidden {
			t.Errorf("remote pause-all missing form header must be 403: got %d", w.Code)
		}
		w = h.do(http.MethodPost, prefix+"all/confirm", map[string]string{"action": "pause", "form": prep.Form}, nil)
		var conf remotePrepareReply
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
			t.Fatalf("remote %s pause-all confirm: %d %s", prefix, w.Code, w.Body.String())
		}
		w = h.do(http.MethodPost, prefix+"all/confirm", map[string]string{"action": "pause", "form": prep.Form}, nil)
		var replay remotePrepareReply
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &replay) != nil || replay.Result == nil || replay.Result.Outcome != "review_again" {
			t.Fatalf("remote %s pause-all replay: %d %s", prefix, w.Code, w.Body.String())
		}
	}

	w := h.do(http.MethodPost, "/api/v2/loops/all/prepare", map[string]string{"action": "stop"}, nil)
	var stopPrep remotePrepareReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &stopPrep) != nil || stopPrep.Preview == nil || stopPrep.Form == "" {
		t.Fatalf("remote stop-all prepare: %d %s", w.Code, w.Body.String())
	}
	w = h.do(http.MethodPost, "/api/v2/loops/all/confirm", map[string]string{"action": "stop", "form": stopPrep.Form}, nil)
	var stopConf remotePrepareReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &stopConf) != nil || stopConf.Result == nil || stopConf.Result.Outcome != "done" {
		t.Fatalf("remote stop-all confirm: %d %s", w.Code, w.Body.String())
	}
	if len(groupApplied) != 3 {
		t.Errorf("expected 3 remote group applications, got %v", groupApplied)
	}

	for _, tc := range []struct {
		path   string
		action string
	}{
		{"/api/v2/loops/all/prepare", "resume"},
		{"/api/v2/loops/all/prepare", "ignore"},
		{"/api/v2/loops/all/prepare", "archive"},
		{"/api/v2/loops/example-loop/prepare", "ignore"},
		{"/api/v2/loops/example-loop/prepare", "unignore"},
		{"/api/v2/loops/example-loop/prepare", "archive"},
		{"/api/v2/loops/example-loop/prepare", "unarchive"},
	} {
		if w := h.do(http.MethodPost, tc.path, map[string]string{"action": tc.action}, nil); w.Code != http.StatusForbidden {
			t.Errorf("remote %s %s must be 403, got %d %s", tc.path, tc.action, w.Code, w.Body.String())
		}
	}

	d, _ := clientReviewWorld(t)
	api, err := newStudioAPI(d, 5*time.Millisecond, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.close)
	rb := remoteStudioBackend{api: api}
	snapBytes, err := rb.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("remote snapshot: %v", err)
	}
	if strings.Contains(string(snapBytes), `"repository"`) {
		t.Errorf("remote snapshot leaked repository: %s", snapBytes)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	ch, err := rb.Subscribe(ctx)
	if err != nil {
		t.Fatalf("remote subscribe: %v", err)
	}
	select {
	case msg := <-ch:
		if strings.Contains(string(msg), `"repository"`) {
			t.Errorf("remote SSE leaked repository: %s", msg)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for remote SSE snapshot")
	}
}
