package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/schedule"
)

type studioScheduleTestFixture struct {
	w           studioWorld
	dir         string
	home        string
	workDir     string
	promptFile  string
	promptText  string
	cronID      string
	everyID     string
	heldID      string
	now         time.Time
	routes      schedule.RouteLookup
	scheduleDir func() (string, error)
}

func setupStudioSchedulesFixture(t *testing.T, allowChanges, readOnly, person bool) studioScheduleTestFixture {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	workDir := filepath.Join(home, "projects", "example-app")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	promptText := "SECRET_SCHEDULE_PROMPT_TEXT_DO_NOT_LEAK"
	promptFile := filepath.Join(home, "prompts", "nightly.md")
	if err := os.MkdirAll(filepath.Dir(promptFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(promptFile, []byte(promptText+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	schedDir := filepath.Join(base, "schedules")
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	routes := func(id string) (schedule.Route, error) {
		switch id {
		case "claude-primary":
			return schedule.Route{
				ID:         "claude-primary",
				Provider:   "claude-code",
				Model:      "claude-sonnet-4-5",
				Effort:     "medium",
				AccountDir: filepath.Join(home, ".claude-secret-acct"),
			}, nil
		case "codex-backup":
			return schedule.Route{
				ID:         "codex-backup",
				Provider:   "codex",
				Model:      "gpt-5-codex",
				Effort:     "high",
				AccountDir: filepath.Join(home, ".codex-secret-acct"),
			}, nil
		default:
			return schedule.Route{}, fmt.Errorf("route %q is not in the standard route list", id)
		}
	}

	st := schedule.Store{Dir: schedDir}
	cronSched, err := schedule.New(schedule.Draft{
		Name:       "Nightly triage",
		Route:      "claude-primary",
		PromptFile: promptFile,
		Workdir:    workDir,
		Trigger:    schedule.Trigger{Kind: schedule.KindCron, Cron: "0 10 * * *", Timezone: "UTC"},
	}, now.Add(-2*time.Hour), routes)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Add(cronSched); err != nil {
		t.Fatal(err)
	}
	if err := st.Enable(cronSched.ID, cronSched.Revision, now.Add(-time.Hour), routes); err != nil {
		t.Fatal(err)
	}

	everySched, err := schedule.New(schedule.Draft{
		Name:       "Six-hour audit",
		Route:      "codex-backup",
		PromptFile: promptFile,
		Workdir:    workDir,
		Trigger:    schedule.Trigger{Kind: schedule.KindEvery, Every: "6h", Anchor: now.Add(-3 * time.Hour)},
	}, now.Add(-3*time.Hour), routes)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Add(everySched); err != nil {
		t.Fatal(err)
	}

	heldSched, err := schedule.New(schedule.Draft{
		Name:       "Held check",
		Route:      "claude-primary",
		PromptFile: promptFile,
		Workdir:    workDir,
		Trigger:    schedule.Trigger{Kind: schedule.KindEvery, Every: "1h", Anchor: now.Add(-2 * time.Hour)},
	}, now.Add(-2*time.Hour), routes)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Add(heldSched); err != nil {
		t.Fatal(err)
	}
	if err := st.Enable(heldSched.ID, heldSched.Revision, now.Add(-90*time.Minute), routes); err != nil {
		t.Fatal(err)
	}

	exitZero := 0
	if err := st.Update(func(f *schedule.File) error {
		f.LastPass = now.Add(-30 * time.Second)
		f.Occurrences = append(f.Occurrences,
			schedule.Occurrence{
				ID:       cronSched.ID + "@manual-secret-key-1",
				Schedule: cronSched.ID,
				Kind:     schedule.KindManual,
				State:    schedule.StateSucceeded,
				Revision: cronSched.Revision,
				Recorded: now.Add(-45 * time.Minute),
				Started:  now.Add(-45 * time.Minute),
				Ended:    now.Add(-40 * time.Minute),
				ExitCode: &exitZero,
			},
			schedule.Occurrence{
				ID:       heldSched.ID + "@manual-secret-hold-key",
				Schedule: heldSched.ID,
				Kind:     schedule.KindManual,
				State:    schedule.StateUnknown,
				Reason:   schedule.ReasonExecutorGone,
				Revision: heldSched.Revision,
				Recorded: now.Add(-20 * time.Minute),
				Started:  now.Add(-20 * time.Minute),
			},
		)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	w, _ := newStudioWorld(t, "")
	dirFn := func() (string, error) { return schedDir, nil }
	nowFn := func() time.Time { return now }
	w.h.studio.schedules = &studioScheduleSource{
		dir:    dirFn,
		routes: routes,
		home:   func() (string, error) { return home, nil },
		now:    nowFn,
	}
	if readOnly {
		w.h.changes = nil
	} else {
		w.h.changes.controlsOnly = !allowChanges
		w.h.changes.caller = ""
		w.h.changes.supervised = false
		w.h.changes.now = nowFn
		w.h.changes.scheduleDir = dirFn
		w.h.changes.scheduleRoutes = routes
		w.h.changes.personSession = func(string) bool { return person }
	}

	return studioScheduleTestFixture{
		w:           w,
		dir:         schedDir,
		home:        home,
		workDir:     workDir,
		promptFile:  promptFile,
		promptText:  promptText,
		cronID:      cronSched.ID,
		everyID:     everySched.ID,
		heldID:      heldSched.ID,
		now:         now,
		routes:      routes,
		scheduleDir: dirFn,
	}
}

func TestStudioSchedulesGetListNextRunsAndRedaction(t *testing.T) {
	fx := setupStudioSchedulesFixture(t, true, false, true)

	rec := fx.w.request(http.MethodGet, studioSchedulesPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET schedules = %d %s", rec.Code, rec.Body)
	}
	studioValidateServed(t, "schedulesDoc", rec.Body.Bytes())
	var doc studioSchedules
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if doc.SchemaVersion != studioSchemaVersion || doc.Identifiers || doc.Executor != "recent" || doc.LastPass == nil {
		t.Fatalf("header: %+v", doc)
	}
	if doc.Caps.MaxConcurrent != 1 || doc.Caps.MinSpacingMinutes != 15 || doc.Caps.MaxPerDay != 96 || doc.Caps.RunningOnDevice {
		t.Fatalf("caps: %+v", doc.Caps)
	}
	if len(doc.Schedules) != 3 {
		t.Fatalf("schedules len = %d, want 3", len(doc.Schedules))
	}

	byID := map[string]studioScheduleItem{}
	for _, it := range doc.Schedules {
		byID[it.ID] = it
	}
	cronItem := byID[fx.cronID]
	if !cronItem.Enabled || cronItem.State != "enabled" || cronItem.NextRunBasis != "cron" || cronItem.NextRunAt == nil {
		t.Fatalf("cron item: %+v", cronItem)
	}
	wantNext := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	if !cronItem.NextRunAt.Equal(wantNext) || len(cronItem.NextRuns) != 3 {
		t.Fatalf("cron next runs: %v %v", cronItem.NextRunAt, cronItem.NextRuns)
	}
	if cronItem.LastRun == nil || cronItem.LastRun.State != schedule.StateSucceeded || cronItem.LastRun.ID != "" {
		t.Fatalf("cron last run redacted: %+v", cronItem.LastRun)
	}
	if cronItem.Caps.RunsLast24h != 1 || cronItem.Caps.MaxPerDay != 96 || cronItem.Caps.AtDailyCap {
		t.Fatalf("cron caps: %+v", cronItem.Caps)
	}
	if cronItem.Target.Provider != "claude-code" || cronItem.Target.ProviderName != "Claude Code" || cronItem.Target.Model != "claude-sonnet-4-5" {
		t.Fatalf("cron target provider/model: %+v", cronItem.Target)
	}
	if cronItem.Target.Route != "" || cronItem.Target.Workdir != "" || cronItem.Target.PromptFile != "" {
		t.Fatalf("cron target leaked identifiers: %+v", cronItem.Target)
	}

	everyItem := byID[fx.everyID]
	if everyItem.Enabled || everyItem.State != "disabled" || everyItem.NextRunBasis != "disabled" || everyItem.NextRunAt != nil || len(everyItem.NextRuns) != 0 {
		t.Fatalf("every item: %+v", everyItem)
	}

	heldItem := byID[fx.heldID]
	if heldItem.State != "held" || heldItem.NextRunBasis != "held" || heldItem.NextRunAt != nil || heldItem.Hold == nil || heldItem.Hold.State != schedule.StateUnknown || heldItem.Hold.OccurrenceID != "" {
		t.Fatalf("held item: %+v", heldItem)
	}

	raw := rec.Body.String()
	for _, secret := range []string{fx.promptText, "claude-primary", "codex-backup", "example-app", "nightly.md", "secret-key-1", "secret-hold-key", ".claude-secret-acct", ".codex-secret-acct"} {
		if strings.Contains(raw, secret) {
			t.Errorf("redacted GET schedules leaked %q: %s", secret, raw)
		}
	}

	recID := fx.w.request(http.MethodGet, studioSchedulesPath+"?identifiers=1", "", nil)
	if recID.Code != http.StatusOK {
		t.Fatalf("GET schedules?identifiers=1 = %d %s", recID.Code, recID.Body)
	}
	var docID studioSchedules
	if err := json.Unmarshal(recID.Body.Bytes(), &docID); err != nil {
		t.Fatalf("decode identifiers: %v", err)
	}
	if !docID.Identifiers {
		t.Fatalf("expected identifiers=true")
	}
	byID2 := map[string]studioScheduleItem{}
	for _, it := range docID.Schedules {
		byID2[it.ID] = it
	}
	c2 := byID2[fx.cronID]
	if c2.Target.Route != "claude-primary" || c2.Target.Workdir != "~/projects/example-app" || c2.Target.PromptFile != "~/prompts/nightly.md" {
		t.Fatalf("identifiers target: %+v", c2.Target)
	}
	if c2.LastRun == nil || !strings.Contains(c2.LastRun.ID, "secret-key-1") {
		t.Fatalf("identifiers lastRun: %+v", c2.LastRun)
	}
	if byID2[fx.heldID].Hold == nil || !strings.Contains(byID2[fx.heldID].Hold.OccurrenceID, "secret-hold-key") {
		t.Fatalf("identifiers hold: %+v", byID2[fx.heldID].Hold)
	}
	rawID := recID.Body.String()
	for _, neverLeak := range []string{fx.promptText, ".claude-secret-acct", ".codex-secret-acct"} {
		if strings.Contains(rawID, neverLeak) {
			t.Errorf("identifiers=1 still must not leak %q: %s", neverLeak, rawID)
		}
	}

	if rec := fx.w.request(http.MethodPost, studioSchedulesPath, "{}", func(r *http.Request) {
		r.Header.Set(panelFormHeader, "any")
	}); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST schedules = %d, want 405", rec.Code)
	}
	if rec := fx.w.request(http.MethodGet, studioSchedulesPath, "", func(r *http.Request) { r.Header.Del("Cookie") }); rec.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated GET schedules = %d, want 403", rec.Code)
	}
	for _, p := range []string{studioSchedulesPrefix + "prepare", studioSchedulesPrefix + "confirm"} {
		if rec := fx.w.request(http.MethodGet, p, "", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", p, rec.Code)
		}
	}
}

func TestStudioSchedulesGetEmptyDoesNotCreateStore(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	emptyDir := filepath.Join(t.TempDir(), "missing-schedules")
	w.h.studio.schedules = &studioScheduleSource{
		dir:  func() (string, error) { return emptyDir, nil },
		now:  func() time.Time { return dockNow },
		home: func() (string, error) { return "/home/example", nil },
	}
	rec := w.request(http.MethodGet, studioSchedulesPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET empty schedules = %d %s", rec.Code, rec.Body)
	}
	var doc studioSchedules
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.Schedules) != 0 || doc.Executor != "never_ran" {
		t.Fatalf("empty doc: %+v err=%v", doc, err)
	}
	if _, err := os.Stat(emptyDir); !os.IsNotExist(err) {
		t.Fatalf("GET created schedules dir: err=%v", err)
	}
}

func TestStudioSchedulesEnableDisableFlowTokensAndCSRF(t *testing.T) {
	fx := setupStudioSchedulesFixture(t, true, false, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	infoRec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}

	enableBody := fmt.Sprintf(`{"action":"enable","id":%q}`, fx.everyID)
	if rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF = %d, want 403", rec.Code)
	}
	if rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", rec.Code)
	}
	if rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", `{"action":"enable","id":"sch_000000000000"}`, withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown schedule = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", fmt.Sprintf(`{"action":"enable","id":%q,"extra":1}`, fx.everyID), withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", rec.Code)
	}
	if rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", fmt.Sprintf(`{"action":"run_now","id":%q}`, fx.everyID), withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported action = %d, want 400", rec.Code)
	}

	prepRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare enable: %d %s", prepRec.Code, prepRec.Body)
	}
	if prepReply.SchemaVersion != studioSchemaVersion || prepReply.Preview.Action != "enable" || prepReply.Preview.Key != fx.everyID || prepReply.Preview.Form == "" {
		t.Fatalf("preview: %+v", prepReply.Preview)
	}

	wrongActionRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"confirm", fmt.Sprintf(`{"action":"disable","id":%q}`, fx.everyID), withForm(prepReply.Preview.Form))
	var wrongActionReply panelChangeReply
	if wrongActionRec.Code != http.StatusOK || json.Unmarshal(wrongActionRec.Body.Bytes(), &wrongActionReply) != nil || wrongActionReply.Result == nil || wrongActionReply.Result.Outcome != "review_again" {
		t.Fatalf("cross-action confirm: %d %s", wrongActionRec.Code, wrongActionRec.Body)
	}

	prepRec = fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("re-prepare enable: %d %s", prepRec.Code, prepRec.Body)
	}
	wrongSchedRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"confirm", fmt.Sprintf(`{"action":"enable","id":%q}`, fx.cronID), withForm(prepReply.Preview.Form))
	var wrongSchedReply panelChangeReply
	if wrongSchedRec.Code != http.StatusOK || json.Unmarshal(wrongSchedRec.Body.Bytes(), &wrongSchedReply) != nil || wrongSchedReply.Result == nil || wrongSchedReply.Result.Outcome != "review_again" {
		t.Fatalf("cross-schedule confirm: %d %s", wrongSchedRec.Code, wrongSchedRec.Body)
	}

	prepRec = fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("re-prepare enable 2: %d %s", prepRec.Code, prepRec.Body)
	}
	otherSession, err := fx.w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	wrongSessRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"confirm", enableBody, func(r *http.Request) {
		r.Header.Set("Cookie", panelCookieName+"="+otherSession)
		r.Header.Set(panelFormHeader, prepReply.Preview.Form)
	})
	var wrongSessReply panelChangeReply
	if wrongSessRec.Code != http.StatusOK || json.Unmarshal(wrongSessRec.Body.Bytes(), &wrongSessReply) != nil || wrongSessReply.Result == nil || wrongSessReply.Result.Outcome != "review_again" {
		t.Fatalf("cross-session confirm: %d %s", wrongSessRec.Code, wrongSessRec.Body)
	}

	prepRec = fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("re-prepare enable 3: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"confirm", enableBody, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm enable: %d %s", confRec.Code, confRec.Body)
	}

	replayRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"confirm", enableBody, withForm(prepReply.Preview.Form))
	var replayReply panelChangeReply
	if replayRec.Code != http.StatusOK || json.Unmarshal(replayRec.Body.Bytes(), &replayReply) != nil || replayReply.Result == nil || replayReply.Result.Outcome != "review_again" {
		t.Fatalf("replay confirm: %d %s", replayRec.Code, replayRec.Body)
	}

	unchangedRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, withForm(info.Form))
	var unchangedReply panelChangeReply
	if unchangedRec.Code != http.StatusOK || json.Unmarshal(unchangedRec.Body.Bytes(), &unchangedReply) != nil || unchangedReply.Result == nil || unchangedReply.Result.Outcome != "unchanged" {
		t.Fatalf("already enabled prepare: %d %s", unchangedRec.Code, unchangedRec.Body)
	}

	disableBody := fmt.Sprintf(`{"action":"disable","id":%q}`, fx.everyID)
	prepDisRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", disableBody, withForm(info.Form))
	var prepDisReply panelChangeReply
	if prepDisRec.Code != http.StatusOK || json.Unmarshal(prepDisRec.Body.Bytes(), &prepDisReply) != nil || prepDisReply.Preview == nil {
		t.Fatalf("prepare disable: %d %s", prepDisRec.Code, prepDisRec.Body)
	}
	confDisRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"confirm", disableBody, withForm(prepDisReply.Preview.Form))
	var confDisReply panelChangeReply
	if confDisRec.Code != http.StatusOK || json.Unmarshal(confDisRec.Body.Bytes(), &confDisReply) != nil || confDisReply.Result == nil || confDisReply.Result.Outcome != "done" {
		t.Fatalf("confirm disable: %d %s", confDisRec.Code, confDisRec.Body)
	}

	prepDriftRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", enableBody, withForm(info.Form))
	var prepDriftReply panelChangeReply
	if prepDriftRec.Code != http.StatusOK || json.Unmarshal(prepDriftRec.Body.Bytes(), &prepDriftReply) != nil || prepDriftReply.Preview == nil {
		t.Fatalf("prepare drift: %d %s", prepDriftRec.Code, prepDriftRec.Body)
	}
	if err := os.WriteFile(fx.promptFile, []byte("UPDATED_PROMPT_TEXT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	confDriftRec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"confirm", enableBody, withForm(prepDriftReply.Preview.Form))
	var confDriftReply panelChangeReply
	if confDriftRec.Code != http.StatusOK || json.Unmarshal(confDriftRec.Body.Bytes(), &confDriftReply) != nil || confDriftReply.Result == nil || confDriftReply.Result.Outcome != "review_again" {
		t.Fatalf("drift confirm should review_again: %d %s", confDriftRec.Code, confDriftRec.Body)
	}
}

func TestStudioSchedulesLocalPersonOnlyGuards(t *testing.T) {
	secretThread := "thr_example_secret_sched"
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	for _, tc := range []struct {
		name         string
		allowChanges bool
		readOnly     bool
		caller       string
		supervised   bool
		person       bool
		wantSubstr   string
	}{
		{name: "read_only", readOnly: true, wantSubstr: "read-only"},
		{name: "controls_only_person", allowChanges: false, person: true, wantSubstr: "--allow-changes"},
		{name: "bb_thread", allowChanges: true, caller: secretThread, person: false, wantSubstr: "BB thread"},
		{name: "supervised_loop", allowChanges: true, supervised: true, person: true, wantSubstr: "supervised loop"},
		{name: "non_person_session", allowChanges: true, person: false, wantSubstr: "Finder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := setupStudioSchedulesFixture(t, tc.allowChanges, tc.readOnly, tc.person)
			if !tc.readOnly {
				fx.w.h.changes.caller = tc.caller
				fx.w.h.changes.supervised = tc.supervised
				fx.w.h.changes.personSession = func(string) bool { return tc.person }
			}
			formVal := "placeholder-form"
			if !tc.readOnly {
				infoRec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
				var info studioInfo
				if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
					t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
				}
				formVal = info.Form
			}
			for _, req := range []struct {
				path string
				body string
			}{
				{studioSchedulesPrefix + "prepare", fmt.Sprintf(`{"action":"enable","id":%q}`, fx.everyID)},
				{studioSchedulesPrefix + "confirm", fmt.Sprintf(`{"action":"enable","id":%q}`, fx.everyID)},
				{studioSchedulesPrefix + "prepare", fmt.Sprintf(`{"action":"disable","id":%q}`, fx.cronID)},
				{studioSchedulesPrefix + "confirm", fmt.Sprintf(`{"action":"disable","id":%q}`, fx.cronID)},
			} {
				rec := fx.w.request(http.MethodPost, req.path, req.body, withForm(formVal))
				body := rec.Body.String()
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s: status = %d, want 403 (%s)", req.path, rec.Code, body)
				}
				if !strings.HasPrefix(body, "refused:") || !strings.Contains(body, tc.wantSubstr) || strings.Contains(body, secretThread) {
					t.Fatalf("%s: unexpected 403 body: %q", req.path, body)
				}
			}
		})
	}
}

func TestStudioSchedulesRemoteRedactsGetAndRefusesPost(t *testing.T) {
	fx := setupStudioSchedulesFixture(t, true, false, true)
	h := newRemoteHarness(t)
	h.rs.studio.schedules = fx.w.h.studio.schedules
	h.pairAndSignIn()

	getRec := h.do(http.MethodGet, "/api/v2/schedules?identifiers=1", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("remote GET /api/v2/schedules = %d %s", getRec.Code, getRec.Body.String())
	}
	var doc studioSchedules
	if err := json.Unmarshal(getRec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode remote schedules: %v", err)
	}
	if doc.Identifiers || len(doc.Schedules) != 3 {
		t.Fatalf("remote doc: identifiers=%v len=%d", doc.Identifiers, len(doc.Schedules))
	}
	raw := getRec.Body.String()
	for _, secret := range []string{fx.promptText, "claude-primary", "codex-backup", "example-app", "nightly.md", "secret-key-1", "secret-hold-key"} {
		if strings.Contains(raw, secret) {
			t.Errorf("remote GET schedules leaked %q: %s", secret, raw)
		}
	}

	for _, tc := range []struct {
		path string
		body map[string]string
	}{
		{"/api/v2/schedules", map[string]string{"action": "enable", "id": fx.everyID}},
		{"/api/v2/schedules/prepare", map[string]string{"action": "enable", "id": fx.everyID}},
		{"/api/v2/schedules/confirm", map[string]string{"action": "enable", "id": fx.everyID}},
		{"/api/v2/schedules/prepare", map[string]string{"action": "disable", "id": fx.cronID}},
		{"/api/v2/schedules/confirm", map[string]string{"action": "disable", "id": fx.cronID}},
	} {
		rec := h.do(http.MethodPost, tc.path, tc.body, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("remote POST %s = %d, want 403 (%s)", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestStudioSchedulesConcurrentRaceSafety(t *testing.T) {
	fx := setupStudioSchedulesFixture(t, true, false, true)
	infoRec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				rec := fx.w.request(http.MethodGet, studioSchedulesPath, "", nil)
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent GET = %d", rec.Code)
				}
				return
			}
			body := fmt.Sprintf(`{"action":"enable","id":%q}`, fx.everyID)
			rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", body, func(r *http.Request) {
				r.Header.Set(panelFormHeader, info.Form)
			})
			if rec.Code != http.StatusOK {
				t.Errorf("concurrent prepare = %d", rec.Code)
			}
		}(i)
	}
	wg.Wait()
}

func TestStudioSchedulesCommandJobShowsAndOnlyDisables(t *testing.T) {
	fx := setupStudioSchedulesFixture(t, true, false, true)
	old := schedule.Projects
	schedule.Projects = func(slug string) (schedule.Project, error) {
		return schedule.Project{Slug: slug, MemoryDir: filepath.Join(fx.home, "example-memory")}, nil
	}
	t.Cleanup(func() { schedule.Projects = old })
	st := schedule.Store{Dir: fx.dir}
	s, err := schedule.New(schedule.Draft{Name: "Example sweep", Command: schedule.CommandCortexAuditTurns, Slug: "example-project",
		Trigger: schedule.Trigger{Kind: schedule.KindCron, Cron: "30 6 * * *", Timezone: "UTC"}}, fx.now, fx.routes)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Add(s); err != nil {
		t.Fatal(err)
	}
	read := func(path string) studioScheduleItem {
		rec := fx.w.request(http.MethodGet, path, "", nil)
		studioValidateServed(t, "schedulesDoc", rec.Body.Bytes())
		var doc studioSchedules
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
			t.Fatalf("GET %d %s", rec.Code, rec.Body)
		}
		for _, it := range doc.Schedules {
			if it.ID == s.ID {
				return it
			}
		}
		t.Fatal("the command schedule is missing")
		return studioScheduleItem{}
	}
	it := read(studioSchedulesPath)
	if it.Target != (studioScheduleTarget{}) || len(it.Can) != 0 || it.DefinitionError != "" || it.CurrentRevision != s.Revision {
		t.Fatalf("item %+v", it)
	}
	if it = read(studioSchedulesPath + "?identifiers=1"); it.Target != (studioScheduleTarget{}) {
		t.Fatalf("identifiers item %+v", it.Target)
	}
	infoRec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
		t.Fatal(infoRec.Body)
	}
	withForm := func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) }
	rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", fmt.Sprintf(`{"action":"enable","id":%q}`, s.ID), withForm)
	var reply panelChangeReply
	if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" || !strings.Contains(reply.Result.Text, "from your own terminal") {
		t.Fatalf("prepare enable: %d %s", rec.Code, rec.Body)
	}
	if f, _ := st.Load(); f.Schedules[len(f.Schedules)-1].Enabled() {
		t.Fatal("Studio enabled a command schedule")
	}
	if err := st.Enable(s.ID, s.Revision, fx.now, fx.routes); err != nil {
		t.Fatal(err)
	}
	if it = read(studioSchedulesPath); strings.Join(it.Can, ",") != studioScheduleActionDisable {
		t.Fatalf("an enabled command schedule offers %v", it.Can)
	}
	rec = fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", fmt.Sprintf(`{"action":"disable","id":%q}`, s.ID), withForm)
	reply = panelChangeReply{}
	if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("prepare disable: %d %s", rec.Code, rec.Body)
	}
}

func TestStudioScheduleEnableSaysWhetherAnExecutorRuns(t *testing.T) {
	const neverRan = "No schedule executor has ever run on the computer running Looptender, so no schedule runs, even when enabled. Start one in a terminal there and keep it running: looptender schedule daemon."
	const notRunning = "No schedule executor is running on the computer running Looptender, so no schedule runs, even when enabled. Start one in a terminal there and keep it running: looptender schedule daemon."
	const maybeBusy = "If none is running, no schedule runs until you start one: looptender schedule daemon."
	for _, tc := range []struct {
		name            string
		review, confirm time.Duration
		running         bool
		reviewFires     string
		reviewExecutor  string
		confirmFires    string
		confirmExecutor string
	}{
		{"recent", 30 * time.Second, 30 * time.Second, false, "Fires from now on;", "", "Fires from now on;", ""},
		{"never ran", 0, 0, false, "Will not fire until a schedule executor runs;", neverRan, "Will not fire until a schedule executor runs;", neverRan},
		{"stopped", time.Hour, time.Hour, false, "Will not fire until a schedule executor runs;", notRunning, "Will not fire until a schedule executor runs;", notRunning},
		{"maybe busy", time.Hour, time.Hour, true, "Fires only while a schedule executor runs;", maybeBusy, "Fires only while a schedule executor runs;", maybeBusy},
		{"started after the review", time.Hour, 30 * time.Second, false, "Will not fire until a schedule executor runs;", notRunning, "Fires from now on;", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := setupStudioSchedulesFixture(t, true, false, true)
			store := schedule.Store{Dir: fx.dir}
			setPass := func(ago time.Duration) {
				t.Helper()
				if err := store.Update(func(f *schedule.File) error {
					f.LastPass = time.Time{}
					if ago != 0 {
						f.LastPass = fx.now.Add(-ago)
					}
					if tc.running {
						f.Occurrences[0].State = schedule.StateRunning
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			post := func(step, form string) panelChangeReply {
				t.Helper()
				rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+step, fmt.Sprintf(`{"action":"enable","id":%q}`, fx.everyID), func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
				var reply panelChangeReply
				if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
					t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
				}
				return reply
			}
			check := func(where, text, fires, executor string) {
				t.Helper()
				if !strings.Contains(text, fires) || !strings.Contains(text, executor) {
					t.Fatalf("%s = %q, want %q and %q", where, text, fires, executor)
				}
				if executor == "" && strings.Contains(text, "schedule daemon") || executor != "" && strings.Contains(text, "Fires from now on") {
					t.Fatalf("%s contradicts the executor state: %q", where, text)
				}
			}
			setPass(tc.review)
			var info studioInfo
			if err := json.Unmarshal(fx.w.request(http.MethodGet, studioAPIPrefix, "", nil).Body.Bytes(), &info); err != nil {
				t.Fatal(err)
			}
			p := post("prepare", info.Form).Preview
			if p == nil {
				t.Fatal("no review")
			}
			var text strings.Builder
			for _, line := range p.Lines {
				for _, part := range line {
					text.WriteString(part.T)
				}
				text.WriteString("\n")
			}
			check("review", text.String(), tc.reviewFires, tc.reviewExecutor)
			if strings.Contains(text.String(), "Next scheduled run:") != (tc.reviewExecutor == "") {
				t.Fatalf("next run line: %q", text.String())
			}
			caveats := caveatTexts(t, p)
			if tc.reviewExecutor == "" && len(caveats) != 0 || tc.reviewExecutor != "" && (len(caveats) != 1 || !strings.Contains(caveats[0], tc.reviewExecutor)) {
				t.Fatalf("caveats %q", caveats)
			}
			setPass(tc.confirm)
			res := post("confirm", p.Form).Result
			if res == nil || res.Outcome != "done" {
				t.Fatalf("result %+v", res)
			}
			check("result", res.Text, tc.confirmFires, tc.confirmExecutor)
			f, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if s, ok := f.Find(fx.everyID); !ok || !s.Enabled() {
				t.Fatal("the schedule was not enabled")
			}
		})
	}
}
