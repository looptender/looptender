package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/schedule"
)

const scheduleAddRoutesYAML = `version: 1
routes:
  - {id: example-large, provider: claude-code, model: example-model, effort: high, group: example-a, enter: headless}
  - {id: example-codex, provider: codex, model: example-codex-model, effort: high, group: example-b, enter: headless}
  - {id: example-off, provider: claude-code, model: example-model, group: example-c, enter: headless, disabled: true}
  - {id: example-metered, provider: claude-code, model: example-model, group: example-d, enter: headless, billing: metered, account_dir: %s}
`

const scheduleAddPromptText = "Summarise yesterday's changes.\r\n\r\nKeep it short: <b>five</b> lines & no \"quotes\".  \n"

type scheduleAddTest struct {
	studioScheduleTestFixture
	routesFile string
	form       string
	store      schedule.Store
}

func newScheduleAddTest(t *testing.T) *scheduleAddTest {
	t.Helper()
	fx := setupStudioSchedulesFixture(t, true, false, true)
	base := t.TempDir()
	account := filepath.Join(base, "account")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	x := &scheduleAddTest{studioScheduleTestFixture: fx, routesFile: filepath.Join(base, "routes.yaml"), store: schedule.Store{Dir: fx.dir}}
	x.writeRoutes(t, fmt.Sprintf(scheduleAddRoutesYAML, account))
	t.Setenv("LOOPTENDER_ROUTES_FILE", x.routesFile)
	t.Setenv("KEEPGOING_ROUTES_FILE", "")
	t.Setenv("LOOPTENDER_CORTEX_ROOT", filepath.Join(base, "cortex"))
	rec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Form == "" {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	x.form = info.Form
	return x
}

func (x *scheduleAddTest) writeRoutes(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(x.routesFile, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (x *scheduleAddTest) request() studioScheduleAddPrepareRequest {
	return studioScheduleAddPrepareRequest{
		Name: "Example digest", Route: "example-large", Workdir: x.workDir, PromptText: scheduleAddPromptText,
		Trigger: studioScheduleAddTrigger{Kind: "cron", Cron: "0 9 * * 1-5", Timezone: "Europe/Berlin"},
	}
}

func (x *scheduleAddTest) post(t *testing.T, path string, body any, form string) studioScheduleAddReply {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := x.w.request(http.MethodPost, path, string(raw), func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply studioScheduleAddReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.SchemaVersion != studioSchemaVersion {
		t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
	}
	return reply
}

func (x *scheduleAddTest) prepare(t *testing.T, req studioScheduleAddPrepareRequest) *studioScheduleAddPreview {
	t.Helper()
	reply := x.post(t, studioScheduleAddPrepare, req, x.form)
	if reply.Preview == nil {
		t.Fatalf("no preview: %+v", reply.Result)
	}
	return reply.Preview
}

func (x *scheduleAddTest) confirm(t *testing.T, id, form string) studioScheduleAddResult {
	t.Helper()
	reply := x.post(t, studioScheduleAddConfirm, studioScheduleAddConfirmRequest{Action: studioScheduleAddAction, ID: id}, form)
	if reply.Result == nil {
		t.Errorf("no result: %+v", reply)
		return studioScheduleAddResult{}
	}
	return *reply.Result
}

func (x *scheduleAddTest) schedules(t *testing.T) []schedule.Schedule {
	t.Helper()
	f, err := x.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return f.Schedules
}

func (x *scheduleAddTest) promptFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(x.dir, "prompts"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func (x *scheduleAddTest) wantNothingAdded(t *testing.T) {
	t.Helper()
	if n, files := len(x.schedules(t)), x.promptFiles(t); n != 3 || len(files) != 0 {
		t.Fatalf("%d schedules and prompt files %v", n, files)
	}
}

func scheduleAddText(p *studioScheduleAddPreview) string {
	var b strings.Builder
	for _, l := range p.Lines {
		for _, part := range l {
			b.WriteString(part.T)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestStudioScheduleAddOptions(t *testing.T) {
	x := newScheduleAddTest(t)
	base, err := cortexProjectsRoot()
	if err != nil {
		t.Fatal(err)
	}
	projects := map[string]cortexProjectEntry{}
	for slug, path := range map[string]string{"example-app": x.workDir, "example-gone": filepath.Join(x.home, "gone")} {
		projects[path] = cortexProjectEntry{Slug: slug, RepoPath: path, MemoryDir: filepath.Join(base, slug, "memory"), CreatedAt: x.now, UpdatedAt: x.now}
	}
	raw, err := json.Marshal(cortexRegistry{SchemaVersion: cortexSchemaVersion, Projects: projects})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.MkdirAll(base, 0o700), os.WriteFile(filepath.Join(base, cortexRegistryFileName), raw, 0o600)); err != nil {
		t.Fatal(err)
	}
	rec := x.w.request(http.MethodGet, studioScheduleAddOptions, "", nil)
	var got studioScheduleAddOptionsReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("options: %d %s", rec.Code, rec.Body)
	}
	if len(got.Routes) != 2 || got.Routes[0].ID != "example-large" || got.Routes[1].ID != "example-codex" || got.Problem != nil || len(got.Folders) != 1 || got.Folders[0] != (studioScheduleAddFolder{Path: x.workDir, Name: "example-app"}) {
		t.Fatalf("options %+v", got)
	}
	if len(got.UnavailableRoutes) != 2 || !strings.Contains(got.UnavailableRoutes[0].Reason, "switched off") || !strings.Contains(got.UnavailableRoutes[1].Reason, "metered") {
		t.Fatalf("unavailable %+v", got.UnavailableRoutes)
	}
	if got.Executor == nil || got.Executor.State != "recent" || got.Limits.PromptBytes != 256<<10 || got.Limits.DefaultMissed != "coalesce" {
		t.Fatalf("executor %+v limits %+v", got.Executor, got.Limits)
	}
	x.writeRoutes(t, "version: 1\nroutes: [\n")
	if got := x.w.h.changes.studioScheduleAddOptions(); got.Problem == nil || got.Problem.Code != scheduleAddRoutesUnreadable {
		t.Fatalf("unreadable routes: %+v", got.Problem)
	}
	if err := os.Remove(x.routesFile); err != nil {
		t.Fatal(err)
	}
	if got := x.w.h.changes.studioScheduleAddOptions(); got.Problem == nil || got.Problem.Code != scheduleAddNoRoute || got.Routes == nil {
		t.Fatalf("no routes: %+v", got.Problem)
	}
	if rec := x.w.request(http.MethodPost, studioScheduleAddOptions, "{}", func(r *http.Request) { r.Header.Set(panelFormHeader, x.form) }); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST options = %d", rec.Code)
	}
	x.wantNothingAdded(t)
}

func TestStudioScheduleAddSavesExactlyTheReviewedScheduleDisabled(t *testing.T) {
	x := newScheduleAddTest(t)
	p := x.prepare(t, x.request())
	x.wantNothingAdded(t)
	want := []time.Time{time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)}
	if len(p.NextRuns) != 3 || !p.NextRuns[0].Equal(want[0]) || !p.NextRuns[1].Equal(want[1]) || !p.NextRuns[2].Equal(want[2]) {
		t.Fatalf("next runs %v", p.NextRuns)
	}
	if p.Prompt.Text != scheduleAddPromptText || p.Prompt.Source != "typed" || p.Prompt.File != x.store.PromptPath(p.ID) || p.Enabled || p.Missed != "coalesce" || p.Timeout != "30m0s" || p.Caps.MaxPerDay != 96 || p.Route.Model != "example-model" {
		t.Fatalf("preview %+v", p)
	}
	if len(p.Caveats) != 0 || !strings.Contains(scheduleAddText(p), "Wed 2026-12-09 09:00") {
		t.Fatalf("lines %s caveats %v", scheduleAddText(p), p.Caveats)
	}
	res := x.confirm(t, p.ID, p.Form)
	if res.Outcome != "done" || res.Code != scheduleAddSaved || res.ID != p.ID || res.Revision != p.Revision {
		t.Fatalf("confirm %+v", res)
	}
	all := x.schedules(t)
	s := all[len(all)-1]
	if len(all) != 4 || s.ID != p.ID || s.Enabled() || s.Revision != p.Revision || s.Name != p.Name || s.JobKind != "" {
		t.Fatalf("saved %+v", s)
	}
	raw, err := os.ReadFile(s.PromptFile)
	if err != nil || string(raw) != scheduleAddPromptText {
		t.Fatalf("prompt %q %v", raw, err)
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{s.PromptFile: 0o600, filepath.Dir(s.PromptFile): 0o700} {
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != mode {
				t.Fatalf("%s: %v %v", path, st.Mode(), err)
			}
		}
	}
	if rev, err := s.CurrentRevision(scheduleCheckedRoute); err != nil || rev != p.Revision {
		t.Fatalf("the terminal resolves revision %s, not the reviewed %s (%v)", rev, p.Revision, err)
	}
	if err := x.store.Enable(s.ID, p.Revision, x.now, scheduleCheckedRoute); err != nil {
		t.Fatalf("the reviewed revision cannot be enabled: %v", err)
	}
}

func TestStudioScheduleAddFromAPromptFile(t *testing.T) {
	x := newScheduleAddTest(t)
	req := x.request()
	req.PromptText, req.PromptFile, req.Name = "", x.promptFile, "Nightly triage"
	req.Route = "example-codex"
	req.Trigger = studioScheduleAddTrigger{Kind: "every", Every: "6h"}
	req.Missed, req.Timeout = "skip", "45m"
	p := x.prepare(t, req)
	raw, _ := json.Marshal(p)
	if p.Prompt.Source != "file" || p.Prompt.Text != "" || p.Prompt.File != x.promptFile || strings.Contains(string(raw), x.promptText) {
		t.Fatalf("prompt %+v", p.Prompt)
	}
	if len(p.Caveats) != 1 || !strings.Contains(scheduleAddText(p), "(example-codex-model, effort high)") || !strings.Contains(scheduleAddText(p), "already has this name") {
		t.Fatalf("caveats %v in %s", p.Caveats, scheduleAddText(p))
	}
	if err := os.WriteFile(x.promptFile, []byte("Changed after the review.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := x.confirm(t, p.ID, p.Form); res.Outcome != "review_again" || res.Code != scheduleAddChanged || !res.Retry {
		t.Fatalf("confirm after a change %+v", res)
	}
	x.wantNothingAdded(t)
	p = x.prepare(t, req)
	if res := x.confirm(t, p.ID, p.Form); res.Outcome != "done" {
		t.Fatalf("confirm %+v", res)
	}
	all := x.schedules(t)
	if s := all[len(all)-1]; s.PromptFile != x.promptFile || s.Missed != "skip" || s.Enabled() || len(x.promptFiles(t)) != 0 {
		t.Fatalf("saved %+v", s)
	}
}

func TestStudioScheduleAddRepeatedConfirmAddsOne(t *testing.T) {
	x := newScheduleAddTest(t)
	p := x.prepare(t, x.request())
	results := make([]studioScheduleAddResult, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = x.confirm(t, p.ID, p.Form)
		}()
	}
	wg.Wait()
	added := 0
	for _, r := range results {
		if r.Outcome != "done" || r.ID != p.ID {
			t.Fatalf("result %+v", r)
		}
		if r.Code == scheduleAddSaved {
			added++
		} else if r.Code != scheduleAddAlready {
			t.Fatalf("result %+v", r)
		}
	}
	if added != 1 || len(x.schedules(t)) != 4 || len(x.promptFiles(t)) != 1 {
		t.Fatalf("%d confirms added, %d schedules", added, len(x.schedules(t)))
	}
}

func TestStudioScheduleAddConfirmIsBoundToItsReview(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview)
		code   string
	}{
		"wrong form": {func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview) { p.Form = "not-the-form" }, scheduleAddReviewGone},
		"wrong id":   {func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview) { p.ID = "sch_0123456789ab" }, scheduleAddReviewGone},
		"other session": {func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview) {
			f := x.w.h.changes.forms[p.Form]
			f.session = "another-session"
			x.w.h.changes.forms[p.Form] = f
		}, scheduleAddReviewGone},
		"expired": {func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview) {
			x.w.h.changes.now = func() time.Time { return x.now.Add(studioScheduleAddTTL) }
		}, scheduleAddReviewGone},
		"model changed": {func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview) {
			x.writeRoutes(t, "version: 1\nroutes:\n  - {id: example-large, provider: claude-code, model: another-model, effort: high, group: example-a, enter: headless}\n")
		}, scheduleAddChanged},
		"route switched off": {func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview) {
			x.writeRoutes(t, "version: 1\nroutes:\n  - {id: example-large, provider: claude-code, model: example-model, effort: high, group: example-a, enter: headless, disabled: true}\n")
		}, scheduleAddChanged},
		"folder gone": {func(t *testing.T, x *scheduleAddTest, p *studioScheduleAddPreview) {
			if err := os.Remove(x.workDir); err != nil {
				t.Fatal(err)
			}
		}, scheduleAddChanged},
	} {
		t.Run(name, func(t *testing.T) {
			x := newScheduleAddTest(t)
			p := x.prepare(t, x.request())
			tc.change(t, x, p)
			if res := x.confirm(t, p.ID, p.Form); res.Outcome != "review_again" || res.Code != tc.code || !res.Retry {
				t.Fatalf("confirm %+v", res)
			}
			x.wantNothingAdded(t)
		})
	}
}

func TestStudioScheduleAddRefusals(t *testing.T) {
	x := newScheduleAddTest(t)
	for name, tc := range map[string]struct {
		change      func(r *studioScheduleAddPrepareRequest)
		code, field string
	}{
		"no name":         {func(r *studioScheduleAddPrepareRequest) { r.Name = " " }, scheduleAddNameInvalid, "name"},
		"unknown route":   {func(r *studioScheduleAddPrepareRequest) { r.Route = "example-none" }, scheduleAddRouteUnavailable, "route"},
		"route off":       {func(r *studioScheduleAddPrepareRequest) { r.Route = "example-off" }, scheduleAddRouteUnavailable, "route"},
		"metered route":   {func(r *studioScheduleAddPrepareRequest) { r.Route = "example-metered" }, scheduleAddRouteUnavailable, "route"},
		"relative folder": {func(r *studioScheduleAddPrepareRequest) { r.Workdir = "example-app" }, scheduleAddWorkdirInvalid, "workdir"},
		"no prompt":       {func(r *studioScheduleAddPrepareRequest) { r.PromptText = "" }, scheduleAddPromptInvalid, "prompt"},
		"both prompts":    {func(r *studioScheduleAddPrepareRequest) { r.PromptFile = x.promptFile }, scheduleAddPromptInvalid, "prompt"},
		"blank prompt":    {func(r *studioScheduleAddPrepareRequest) { r.PromptText = " \n" }, scheduleAddPromptInvalid, "prompt"},
		"long prompt":     {func(r *studioScheduleAddPrepareRequest) { r.PromptText = strings.Repeat("\x01", 256<<10+1) }, scheduleAddPromptInvalid, "prompt"},
		"no trigger":      {func(r *studioScheduleAddPrepareRequest) { r.Trigger = studioScheduleAddTrigger{} }, scheduleAddTriggerInvalid, "trigger"},
		"too often":       {func(r *studioScheduleAddPrepareRequest) { r.Trigger.Cron = "*/5 * * * *" }, scheduleAddTriggerInvalid, "trigger"},
		"no zone":         {func(r *studioScheduleAddPrepareRequest) { r.Trigger.Timezone = "" }, scheduleAddTimezoneInvalid, "timezone"},
		"device zone":     {func(r *studioScheduleAddPrepareRequest) { r.Trigger.Timezone = "Local" }, scheduleAddTimezoneInvalid, "timezone"},
		"missed rule":     {func(r *studioScheduleAddPrepareRequest) { r.Missed = "catch-up" }, scheduleAddMissedInvalid, "missed"},
		"long limit":      {func(r *studioScheduleAddPrepareRequest) { r.Timeout = "5h" }, scheduleAddTimeoutInvalid, "timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			req := x.request()
			tc.change(&req)
			reply := x.post(t, studioScheduleAddPrepare, req, x.form)
			if r := reply.Result; r == nil || r.Outcome != "refused" || r.Code != tc.code || r.Field != tc.field || !strings.HasSuffix(r.Text, "No schedule was added.") || strings.Contains(r.Text, "--") {
				t.Fatalf("result %+v", r)
			}
		})
	}
	for _, body := range []string{
		`{"name":"x","enabled":true}`, `{"name":"x","command":"cortex-audit-turns"}`, `not json`,
	} {
		if rec := x.w.request(http.MethodPost, studioScheduleAddPrepare, body, func(r *http.Request) { r.Header.Set(panelFormHeader, x.form) }); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", body, rec.Code)
		}
	}
	if rec := x.w.request(http.MethodPost, studioScheduleAddPrepare, "{}", func(r *http.Request) { r.Header.Set(panelFormHeader, "wrong") }); rec.Code != http.StatusForbidden {
		t.Errorf("wrong form = %d", rec.Code)
	}
	x.wantNothingAdded(t)
	if err := x.store.Update(func(f *schedule.File) error {
		for len(f.Schedules) < studioSchedulesMaxItems {
			f.Schedules = append(f.Schedules, schedule.Schedule{ID: fmt.Sprintf("sch_%012d", len(f.Schedules))})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if r := x.post(t, studioScheduleAddPrepare, x.request(), x.form).Result; r == nil || r.Code != scheduleAddTooMany {
		t.Fatalf("full list: %+v", r)
	}
	if err := os.WriteFile(x.store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := x.post(t, studioScheduleAddPrepare, x.request(), x.form).Result; r == nil || r.Code != scheduleAddStoreUnavailable {
		t.Fatalf("unreadable list: %+v", r)
	}
}

func TestStudioScheduleAddReportsAFailedOrUnclearSave(t *testing.T) {
	broken := errors.New("example save failure")
	t.Run("not saved", func(t *testing.T) {
		x := newScheduleAddTest(t)
		x.w.h.changes.scheduleSave = func(schedule.Store, schedule.Schedule) error { return broken }
		p := x.prepare(t, x.request())
		if res := x.confirm(t, p.ID, p.Form); res.Outcome != "failed" || res.Code != scheduleAddNotSaved {
			t.Fatalf("confirm %+v", res)
		}
		x.wantNothingAdded(t)
	})
	t.Run("prompt not saved", func(t *testing.T) {
		x := newScheduleAddTest(t)
		if err := os.WriteFile(filepath.Join(x.dir, "prompts"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		p := x.prepare(t, x.request())
		if res := x.confirm(t, p.ID, p.Form); res.Outcome != "failed" || res.Code != scheduleAddPromptNotSaved || len(x.schedules(t)) != 3 {
			t.Fatalf("confirm %+v", res)
		}
	})
	t.Run("saved with an error", func(t *testing.T) {
		x := newScheduleAddTest(t)
		x.w.h.changes.scheduleSave = func(st schedule.Store, s schedule.Schedule) error {
			return errors.Join(broken, st.Add(s))
		}
		p := x.prepare(t, x.request())
		if res := x.confirm(t, p.ID, p.Form); res.Outcome != "uncertain" || res.Code != scheduleAddUncertain || res.ID != p.ID || len(x.promptFiles(t)) != 1 {
			t.Fatalf("confirm %+v", res)
		}
		if res := x.confirm(t, p.ID, p.Form); res.Code != scheduleAddAlready || len(x.schedules(t)) != 4 {
			t.Fatalf("second confirm %+v", res)
		}
	})
	t.Run("unreadable afterwards", func(t *testing.T) {
		x := newScheduleAddTest(t)
		x.w.h.changes.scheduleSave = func(st schedule.Store, s schedule.Schedule) error {
			return errors.Join(broken, os.WriteFile(st.Path(), []byte("{"), 0o600))
		}
		p := x.prepare(t, x.request())
		for range 2 {
			if res := x.confirm(t, p.ID, p.Form); res.Outcome != "uncertain" || res.ID != p.ID || len(x.promptFiles(t)) != 1 {
				t.Fatalf("confirm %+v", res)
			}
		}
	})
}

func TestStudioScheduleAddSaysWhenNoExecutorRuns(t *testing.T) {
	for state, lastPass := range map[string]time.Duration{"never_ran": 0, "not_running": -time.Hour} {
		t.Run(state, func(t *testing.T) {
			x := newScheduleAddTest(t)
			if err := x.store.Update(func(f *schedule.File) error {
				f.LastPass = time.Time{}
				if lastPass != 0 {
					f.LastPass = x.now.Add(lastPass)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			p := x.prepare(t, x.request())
			if p.Executor.State != state || p.Executor.Command != studioScheduleDaemon || len(p.Caveats) != 1 || !strings.Contains(scheduleAddText(p), "no schedule runs, even when enabled") {
				t.Fatalf("executor %+v caveats %v", p.Executor, p.Caveats)
			}
			res := x.confirm(t, p.ID, p.Form)
			if res.Outcome != "done" || res.Executor == nil || res.Executor.State != state || !strings.Contains(res.Text, "no schedule runs, even when enabled") {
				t.Fatalf("confirm %+v", res)
			}
		})
	}
}

func TestStudioScheduleAddIsAPersonsLocalStep(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		allow, readOnly, sup, person bool
		caller, want                 string
	}{
		{name: "read only", readOnly: true, want: "read-only"},
		{name: "controls only", person: true, want: "--allow-changes"},
		{name: "BB thread", allow: true, person: true, caller: "thr_example", want: "BB thread"},
		{name: "supervised", allow: true, person: true, sup: true, want: "supervised loop"},
		{name: "not a person's session", allow: true, want: "Finder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := setupStudioSchedulesFixture(t, tc.allow, tc.readOnly, tc.person)
			if !tc.readOnly {
				fx.w.h.changes.caller, fx.w.h.changes.supervised = tc.caller, tc.sup
			}
			for path, method := range map[string]string{studioScheduleAddOptions: http.MethodGet, studioScheduleAddPrepare: http.MethodPost, studioScheduleAddConfirm: http.MethodPost} {
				rec := fx.w.request(method, path, `{}`, func(r *http.Request) { r.Header.Set(panelFormHeader, "example") })
				if rec.Code != http.StatusForbidden || !strings.HasPrefix(rec.Body.String(), "refused:") || !strings.Contains(rec.Body.String(), tc.want) || strings.Contains(rec.Body.String(), "thr_example") {
					t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
				}
			}
		})
	}
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	for path, method := range map[string]string{studioScheduleAddOptions: http.MethodGet, studioScheduleAddPrepare: http.MethodPost, studioScheduleAddConfirm: http.MethodPost} {
		var body any
		if method == http.MethodPost {
			body = map[string]string{"action": studioScheduleAddAction}
		}
		if rec := h.do(method, "/"+path, body, nil); rec.Code != http.StatusForbidden {
			t.Errorf("remote %s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

func TestStudioRefusesToEnableAScheduleOnARefusedRoute(t *testing.T) {
	t.Run("switched off", func(t *testing.T) {
		testStudioRefusesRoute(t, ", disabled: true}", "{}", "This route is switched off in the standard route list.", schedule.ReasonRouteOff)
	})
	t.Run("unreadable settings", func(t *testing.T) {
		testStudioRefusesRoute(t, "}", "{", scheduleSettingsUnreadable, schedule.ReasonRouteBillingUnreadable)
	})
}

func testStudioRefusesRoute(t *testing.T, routeEnd, settings, refusal, reason string) {
	x := newScheduleAddTest(t)
	account := filepath.Join(filepath.Dir(x.routesFile), "account")
	on := fmt.Sprintf("version: 1\nroutes:\n  - {id: example-large, provider: claude-code, model: example-model, group: example-a, enter: headless, account_dir: %s}\n", account)
	set := func(routes, settings string) {
		t.Helper()
		x.writeRoutes(t, routes)
		if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	allow := func() { t.Helper(); set(on, "{}") }
	refuse := func() { t.Helper(); set(strings.Replace(on, "}", routeEnd, 1), settings) }
	x.w.h.studio.schedules.routes = scheduleCheckedRoute
	x.w.h.changes.scheduleRoutes = nil
	allow()
	s, err := schedule.New(schedule.Draft{Name: "Example", Route: "example-large", PromptFile: x.promptFile, Workdir: x.workDir,
		Trigger: schedule.Trigger{Kind: schedule.KindEvery, Every: "6h"}}, x.now, scheduleCheckedRoute)
	if err == nil {
		err = x.store.Add(s)
	}
	if err != nil {
		t.Fatal(err)
	}
	post := func(step, form string) panelChangeReply {
		t.Helper()
		rec := x.w.request(http.MethodPost, studioSchedulesPrefix+step, fmt.Sprintf(`{"action":"enable","id":%q}`, s.ID), func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		var reply panelChangeReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
		}
		return reply
	}
	item := func() studioScheduleItem {
		t.Helper()
		rec := x.w.request(http.MethodGet, studioSchedulesPath, "", nil)
		studioValidateServed(t, "schedulesDoc", rec.Body.Bytes())
		var doc studioSchedules
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Schedules[len(doc.Schedules)-1]
	}
	refused := func(where string, reply panelChangeReply) {
		t.Helper()
		if r := reply.Result; r == nil || r.Outcome != "refused" || r.Text != "The schedule cannot be enabled. "+refusal+" Nothing was changed." {
			t.Fatalf("%s: %+v", where, reply)
		}
		if item().Enabled {
			t.Fatalf("%s enabled the schedule", where)
		}
	}

	review := post("prepare", x.form).Preview
	if review == nil {
		t.Fatal("no review")
	}
	refuse()
	refused("confirm", post("confirm", review.Form))
	refused("prepare", post("prepare", x.form))
	if it := item(); it.State != "disabled" || it.DefinitionError != refusal || len(it.Can) != 0 {
		t.Fatalf("disabled item %+v", it)
	}

	allow()
	if r := post("confirm", post("prepare", x.form).Preview.Form).Result; r == nil || r.Outcome != "done" {
		t.Fatalf("enable: %+v", r)
	}
	refuse()
	if _, err := schedule.Pass(t.Context(), x.store, func() time.Time { return x.now.Add(6 * time.Hour) }, &scheduleFakeRunner{}, scheduleCheckedRoute); err != nil {
		t.Fatal(err)
	}
	it := item()
	if it.State != "enabled" || it.RevisionChanged || it.CurrentRevision != s.Revision || it.NextRunBasis != "unavailable" || it.NextRunAt != nil || it.DefinitionError != refusal ||
		it.Hold != nil || it.Caps.RunsLast24h != 0 || it.LastRun == nil || it.LastRun.State != schedule.StateSkipped || it.LastRun.Reason != reason || len(it.Can) != 1 || it.Can[0] != "disable" {
		t.Fatalf("enabled item %+v last %+v", it, it.LastRun)
	}
	allow()
	if it := item(); it.State != "enabled" || it.DefinitionError != "" || it.NextRunAt == nil {
		t.Fatalf("restored item %+v", it)
	}
}
