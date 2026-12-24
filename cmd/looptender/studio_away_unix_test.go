//go:build unix

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

type studioAwayWorld struct {
	*awayFixture
	w    studioWorld
	form string
}

func newStudioAwayWorld(t *testing.T, allowChanges, person bool, presence PresenceVerifier) studioAwayWorld {
	t.Helper()
	f := newAwayFixture(t, awayT0)
	w, d, form := newStudioApprovalsWorld(t, allowChanges, person, presence)
	d.directory = filepath.Join(f.dir, "registry")
	w.h.changes.reader = d
	return studioAwayWorld{awayFixture: f, w: w, form: form}
}

func (s studioAwayWorld) post(t *testing.T, step, form, body string) (int, panelChangeReply, string) {
	t.Helper()
	rec := s.w.request(http.MethodPost, studioAwayPrefix+step, body, func(r *http.Request) {
		if form != "" {
			r.Header.Set(panelFormHeader, form)
		}
	})
	var reply panelChangeReply
	_ = json.Unmarshal(rec.Body.Bytes(), &reply)
	return rec.Code, reply, rec.Body.String()
}

func (s studioAwayWorld) run(t *testing.T, body string) panelChangeReply {
	t.Helper()
	code, prep, raw := s.post(t, "prepare", s.form, body)
	if code != http.StatusOK || prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("prepare %s = %d %s", body, code, raw)
	}
	code, conf, raw := s.post(t, "confirm", prep.Preview.Form, body)
	if code != http.StatusOK || conf.Result == nil {
		t.Fatalf("confirm %s = %d %s", body, code, raw)
	}
	return conf
}

func (s studioAwayWorld) doc(t *testing.T, identifiers bool) (studioAwayDoc, []byte) {
	t.Helper()
	path := studioAwayPath
	if identifiers {
		path += "?identifiers=1"
	}
	rec := s.w.request(http.MethodGet, path, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET away = %d %s", rec.Code, rec.Body.String())
	}
	var doc studioAwayDoc
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "awayDoc", rec.Body.Bytes())
	return doc, rec.Body.Bytes()
}

const studioAwayStart = `{"action":"start","level":"quiet","forMinutes":120,"scope":["project:example-app"]}`

func TestStudioAwayStartAndEndFromAPersonsSession(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	for _, req := range []string{studioAwayStart, `{"action":"end"}`} {
		studioValidateServed(t, map[bool]string{true: "awayStartRequest", false: "awayEndRequest"}[strings.Contains(req, "start")], []byte(req))
	}
	doc, _ := s.doc(t, true)
	if doc.State.Active || !doc.CanStart || len(doc.Levels) != 4 || !doc.Levels[0].Available || !doc.Levels[1].Available || doc.Levels[2].Available || doc.Levels[3].Available || len(doc.Projects) != 1 || doc.Projects[0] != "example-app" || doc.Summary != nil {
		t.Fatalf("doc before = %+v", doc)
	}
	conf := s.run(t, studioAwayStart)
	if conf.Result.Outcome != "done" || !strings.Contains(conf.Result.Text, "BB push accepted the notice") {
		t.Fatalf("start = %+v", conf.Result)
	}
	r, err := away.Load(s.awayDir)
	if err != nil || r == nil || !r.Active() || r.Level != away.Quiet || !r.Until.Equal(awayT0.Add(2*time.Hour)) || r.By.Kind != away.ByPerson || r.Notice != away.NoticeAccepted {
		t.Fatalf("record = %+v %v", r, err)
	}
	if p := s.pushes(); len(p) != 1 || strings.Contains(p[0], "example-app") || strings.Contains(p[0], "example-loop") {
		t.Fatalf("pushes = %q", p)
	}
	doc, _ = s.doc(t, true)
	if !doc.State.Active || doc.State.ID != r.ID || len(doc.State.Scope) != 1 || doc.Summary == nil || !doc.Summary.Ongoing {
		t.Fatalf("doc while away = %+v", doc)
	}
	masked, raw := s.doc(t, false)
	if len(masked.State.Scope) != 0 || len(masked.Summary.Scope) != 0 || strings.Contains(string(raw), "project:example-app") {
		t.Fatalf("scope leaked without ?identifiers=1: %s", raw)
	}
	snap := s.w.request(http.MethodGet, studioSnapshotPath, "", nil)
	studioValidateServed(t, "snapshot", snap.Body.Bytes())
	if !strings.Contains(snap.Body.String(), `"away":{"active":true`) {
		t.Fatalf("snapshot has no away state: %s", snap.Body.String())
	}

	awayNow = func() time.Time { return awayT0.Add(time.Hour) }
	conf = s.run(t, `{"action":"end"}`)
	if conf.Result.Outcome != "done" {
		t.Fatalf("end = %+v", conf.Result)
	}
	r, _ = away.Load(s.awayDir)
	if r.Active() || r.EndedBy != away.EndPerson || !r.EndedAt.Equal(awayT0.Add(time.Hour)) {
		t.Fatalf("ended record = %+v", r)
	}
	doc, _ = s.doc(t, true)
	if doc.State.Active || doc.State.EndedBy != away.EndPerson || doc.Summary == nil || doc.Summary.Ongoing {
		t.Fatalf("doc after = %+v", doc)
	}
	code, again, _ := s.post(t, "prepare", s.form, `{"action":"end"}`)
	if code != http.StatusOK || again.Result == nil || again.Result.Outcome != "unchanged" {
		t.Fatalf("second end = %d %+v", code, again)
	}
}

func TestStudioAwayStartIsAPersonsStep(t *testing.T) {
	s := newStudioAwayWorld(t, true, false, studioFakePresence{})
	if doc, _ := s.doc(t, true); doc.CanStart {
		t.Fatal("an agent session may start away mode")
	}
	code, prep, raw := s.post(t, "prepare", s.form, studioAwayStart)
	if code != http.StatusOK || prep.Preview != nil || prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("agent start = %d %s", code, raw)
	}
	if r, _ := away.Load(s.awayDir); r != nil {
		t.Fatalf("record written: %+v", r)
	}

	c := newStudioAwayWorld(t, false, true, studioFakePresence{})
	if code, _, raw := c.post(t, "prepare", c.form, studioAwayStart); code != http.StatusForbidden || !strings.Contains(raw, "only allows loop controls") {
		t.Fatalf("controls-only start = %d %s", code, raw)
	}
}

func TestStudioAwayEndFromAnAgentSessionIsRecordedAsLowered(t *testing.T) {
	s := newStudioAwayWorld(t, true, false, studioFakePresence{})
	if code, out, errs := s.cmd("afk", "--for", "2h"); code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	if conf := s.run(t, `{"action":"end"}`); conf.Result.Outcome != "done" {
		t.Fatalf("end = %+v", conf.Result)
	}
	r, _ := away.Load(s.awayDir)
	if r.Active() || r.EndedBy != away.EndAgent {
		t.Fatalf("record = %+v", r)
	}
}

func TestStudioAwayRefusesBadRequestsAndASwappedConfirm(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	for _, body := range []string{
		`{"action":"end","level":"quiet"}`,
		`{"action":"start","level":"quiet","scope":["loop:example-loop"]}`,
		`{"action":"start","level":"quiet","scope":[]}`,
		`{"action":"start","level":"quiet","scope":["project:example-app","project:example-api"]}`,
		`{"action":"start","level":"quiet","forMinutes":4,"scope":["project:example-app"]}`,
		`{"action":"start","level":"quiet","forMinutes":60,"until":"2030-03-04T12:00:00Z","scope":["project:example-app"]}`,
		`{"action":"start","level":"quiet","scope":["project:example-app"],"extra":1}`,
		`{"action":"start","level":"unleashed","scope":["project:example-app"]}`,
		`{"action":"start","level":"extended","scope":["project:example-app"],"extras":["deploy-on-merge"]}`,
		`{"action":"start","level":"extended","scope":["project:example-app"]}`,
		`{"action":"start","level":"","scope":["project:example-app"]}`,
		`{"action":"start","scope":["project:example-app"]}`,
		`{"action":"leave"}`,
		`{"action":"start","level":"quiet","scope":["project:example-app"],"digestEvery":""}`,
		`{"action":"start","level":"quiet","scope":["project:example-app"],"digestEvery":"3h"}`,
		`{"action":"start","level":"quiet","scope":["project:example-app"],"digestEvery":null}`,
		`{"action":"end","digestEvery":"2h"}`,
		`{"action":"end"} {}`,
	} {
		if code, _, raw := s.post(t, "prepare", s.form, body); code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", body, code, raw)
		}
	}
	if code, _, _ := s.post(t, "prepare", "", studioAwayStart); code != http.StatusForbidden {
		t.Fatalf("prepare without the form = %d", code)
	}
	_, prep, _ := s.post(t, "prepare", s.form, studioAwayStart)
	if prep.Preview == nil {
		t.Fatal("no preview")
	}
	_, conf, _ := s.post(t, "confirm", prep.Preview.Form, strings.Replace(studioAwayStart, "120", "240", 1))
	if conf.Result == nil || conf.Result.Outcome != "review_again" {
		t.Fatalf("a changed request confirmed: %+v", conf)
	}
	if r, _ := away.Load(s.awayDir); r != nil {
		t.Fatalf("record written: %+v", r)
	}
	_, conf, _ = s.post(t, "confirm", prep.Preview.Form, studioAwayStart)
	if conf.Result == nil || conf.Result.Outcome != "review_again" {
		t.Fatalf("a used review confirmed: %+v", conf)
	}
}

func TestStudioAwayWithNoChannelAsksForPresence(t *testing.T) {
	var asked atomic.Int32
	s := newStudioAwayWorld(t, true, true, studioFakePresence{available: true, ok: false, asked: &asked})
	s.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
	conf := s.run(t, studioAwayStart)
	if conf.Result.Outcome != "refused" || asked.Load() != 1 {
		t.Fatalf("declined = %+v asked %d", conf.Result, asked.Load())
	}
	if r, _ := away.Load(s.awayDir); r != nil {
		t.Fatalf("record written without presence: %+v", r)
	}
	s.w.h.changes.presence = studioFakePresence{available: true, ok: true, asked: &asked}
	conf = s.run(t, studioAwayStart)
	if conf.Result.Outcome != "done" || !strings.Contains(conf.Result.Text, "No channel is set up") {
		t.Fatalf("confirmed = %+v", conf.Result)
	}
	r, _ := away.Load(s.awayDir)
	if r == nil || r.By.Check != away.CheckPresence || r.Notice != away.NoticeNoChannel {
		t.Fatalf("record = %+v", r)
	}
	s.w.h.changes.presence = studioFakePresence{}
	if code, prep, raw := s.post(t, "prepare", s.form, studioAwayStart); code != http.StatusOK || prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("no presence check available = %d %s", code, raw)
	}
}

func TestStudioAwayWhenNoChannelAcceptsTheNotice(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{available: true, ok: false})
	write(t, s.pushLog+".fail", "", 0o600)
	conf := s.run(t, studioAwayStart)
	if conf.Result.Outcome != "refused" || !strings.Contains(conf.Result.Text, "ended at once") {
		t.Fatalf("unseen = %+v", conf.Result)
	}
	r, _ := away.Load(s.awayDir)
	if r == nil || r.Active() || r.EndedBy != away.EndUnseen {
		t.Fatalf("record = %+v", r)
	}
	doc, _ := s.doc(t, true)
	if doc.State.EndedBy != away.EndUnseen || doc.State.Notice != away.NoticeNone {
		t.Fatalf("doc = %+v", doc.State)
	}
}

func TestStudioAwayIsRefusedFromARemoteDevice(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	if w := h.do(http.MethodGet, "/"+studioAwayPath, nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("remote GET = %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/" + studioAwayPrefix + "prepare", "/" + studioAwayPrefix + "confirm"} {
		if w := h.do(http.MethodPost, path, map[string]string{"action": "end"}, nil); w.Code != http.StatusForbidden {
			t.Fatalf("remote POST %s = %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestStudioAwayListIsReadOnly(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	rec := s.w.request(http.MethodPost, studioAwayPath, `{"action":"end"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, s.form) })
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST away = %d", rec.Code)
	}
}

func TestStudioAwayOffersProjectsToAPersonWithoutIdentifiers(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	doc, _ := s.doc(t, false)
	if !doc.CanStart || len(doc.Projects) != 1 || doc.Projects[0] != "example-app" {
		t.Fatalf("doc = %+v", doc)
	}
	body := `{"action":"start","level":"quiet","forMinutes":60,"scope":["project:` + doc.Projects[0] + `"]}`
	if conf := s.run(t, body); conf.Result.Outcome != "done" {
		t.Fatalf("start = %+v", conf.Result)
	}

	a := newStudioAwayWorld(t, true, false, studioFakePresence{})
	if doc, raw := a.doc(t, false); doc.CanStart || len(doc.Projects) != 0 || strings.Contains(string(raw), "example-app") {
		t.Fatalf("an agent session got project names: %s", raw)
	}
}

func TestStudioAwayWithholdsDecisionFilesWithoutIdentifiers(t *testing.T) {
	s := newStudioAwayWorld(t, true, false, studioFakePresence{})
	if code, out, errs := s.cmd("afk"); code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	awayJournal(t, s.cortexMemory(t, "example-app", s.repo), "decisions/retry-budget.md")
	full, _ := s.doc(t, true)
	if full.Summary == nil || len(full.Summary.Decisions) != 1 || full.Summary.Decisions[0].File != "decisions/retry-budget.md" {
		t.Fatalf("full summary = %+v", full.Summary)
	}
	masked, raw := s.doc(t, false)
	if masked.Summary == nil || len(masked.Summary.Decisions) != 1 || masked.Summary.Decisions[0].File != studioWithheld || strings.Contains(string(raw), "retry-budget") {
		t.Fatalf("decision file leaked: %s", raw)
	}
}

func TestStudioAwayStartChecksThePersonAgainAtConfirm(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	code, prep, raw := s.post(t, "prepare", s.form, studioAwayStart)
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("prepare = %d %s", code, raw)
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	_, conf, raw := s.post(t, "confirm", prep.Preview.Form, studioAwayStart)
	if conf.Result == nil || conf.Result.Outcome != "refused" {
		t.Fatalf("confirm from a session that lost person authority = %s", raw)
	}
	if r, _ := away.Load(s.awayDir); r != nil {
		t.Fatalf("record written: %+v", r)
	}
}

func TestStudioAwayTakesADigestCadenceAndServesTheDigests(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	body := `{"action":"start","level":"quiet","scope":["project:example-app"],"digestEvery":"4h"}`
	studioValidateServed(t, "awayStartRequest", []byte(body))
	_, prep, raw := s.post(t, "prepare", s.form, body)
	if prep.Preview == nil || !strings.Contains(raw, "a digest every 4h") {
		t.Fatalf("the review does not state the cadence: %s", raw)
	}
	_, conf, _ := s.post(t, "confirm", prep.Preview.Form, strings.Replace(body, "4h", "1h", 1))
	if conf.Result == nil || conf.Result.Outcome != "review_again" {
		t.Fatalf("a changed cadence confirmed: %+v", conf)
	}
	if conf := s.run(t, body); conf.Result.Outcome != "done" {
		t.Fatalf("start = %+v", conf.Result)
	}
	s.digestAt(t, 4*time.Hour)
	doc, raw2 := s.doc(t, false)
	if d := doc.State.Digest; d == nil || d.Every != "4h" || d.Sent != 1 || d.Held != 0 || !d.LastAt.Equal(awayT0.Add(4*time.Hour)) {
		t.Fatalf("state digest = %+v", d)
	}
	if len(doc.Digests) != 1 || doc.Digests[0].N != 1 || !doc.Digests[0].At.Equal(awayT0.Add(4*time.Hour)) || strings.Contains(string(raw2), "flushAt") {
		t.Fatalf("digests = %s", raw2)
	}
}

func TestStudioAwayReviewSaysQuietLowersRoutine(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	_, prep, raw := s.post(t, "prepare", s.form, studioAwayStart)
	if prep.Preview == nil || !strings.Contains(raw, "agents in scope are told you are away with their next wake") || strings.Contains(raw, "This lowers the current level") {
		t.Fatalf("a first start = %s", raw)
	}
	s.afk(t)
	if r := s.record(t); r.Level != away.Routine {
		t.Fatalf("afk started at %s", r.Level)
	}
	_, prep, raw = s.post(t, "prepare", s.form, studioAwayStart)
	if prep.Preview == nil || !strings.Contains(raw, "This lowers the current level, routine, to quiet.") {
		t.Fatalf("the review hides the lower level: %s", raw)
	}
}

func TestStudioAwayStartsRoutineAndSaysWhatItHandsOver(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t, "--level", "quiet")
	body := strings.Replace(studioAwayStart, "quiet", "routine", 1)
	studioValidateServed(t, "awayStartRequest", []byte(body))
	_, _, raw := s.post(t, "prepare", s.form, body)
	for _, want := range []string{"Stay away · Routine", "recording each one", "This raises the current level, quiet, to routine.", "No permission, route, control or hold changes."} {
		if !strings.Contains(raw, want) {
			t.Fatalf("the review does not say %q: %s", want, raw)
		}
	}
	if conf := s.run(t, body); conf.Result.Outcome != "done" || !strings.Contains(conf.Result.Text, "Away mode is on at Routine.") {
		t.Fatalf("start = %+v", conf.Result)
	}
	if r := s.record(t); r.Level != away.Routine || r.By.Kind != away.ByPerson {
		t.Fatalf("record = %+v", r)
	}
}

func TestStudioAwayEndSaysTheRecordCouldNotBeRead(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t)
	if err := os.WriteFile(filepath.Join(s.awayDir, away.StateName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, raw := s.post(t, "prepare", s.form, `{"action":"end"}`); !strings.Contains(raw, "could not be read") || strings.Contains(raw, "You are not away") {
		t.Fatalf("end over an unreadable record = %s", raw)
	}
}

func TestStudioAwayServesExtrasAndLevelChanges(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t)
	if d, raw := s.doc(t, false); len(d.State.Extras) != 0 || d.Summary == nil || len(d.Summary.LevelChanges) != 0 || strings.Contains(string(raw), `"extras"`) || strings.Contains(string(raw), `"levelChanges"`) {
		t.Fatalf("a Routine absence that never changed = %s", raw)
	}
	extras := []string{away.Extras[0], away.Extras[1]}
	if _, err := away.Update(s.awayDir, func(cur *away.Record, _ bool) (away.Change, error) {
		next := *cur
		next.Level, next.Extras = away.Extended, extras
		next.By.Check, next.Generation = away.CheckPresence, cur.Generation+1
		next.Changes = []away.LevelChange{{At: awayNow().UTC(), From: away.Routine, To: away.Extended, By: away.ByPerson, ToExtras: extras}}
		return away.Change{Next: &next}, nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, identifiers := range []bool{false, true} {
		d, raw := s.doc(t, identifiers)
		if d.State.Level != away.Extended || !slices.Equal(d.State.Extras, extras) || d.Summary == nil || !slices.Equal(d.Summary.Extras, extras) || len(d.Summary.LevelChanges) != 1 {
			t.Fatalf("an Extended absence = %s", raw)
		}
		if c := d.Summary.LevelChanges[0]; c.From != away.Routine || c.To != away.Extended || c.By != away.ByPerson || !slices.Equal(c.ToExtras, extras) {
			t.Fatalf("level change = %+v", c)
		}
	}
	if st := studioAwaySnapshot(false); !slices.Equal(st.Extras, extras) {
		t.Fatalf("the snapshot leaves the extras out: %+v", st)
	}
	if _, err := away.Update(s.awayDir, func(cur *away.Record, _ bool) (away.Change, error) {
		next, err := away.Lower(cur, away.Quiet, away.ByAgent, awayNow().UTC())
		return away.Change{Next: &next}, err
	}); err != nil {
		t.Fatal(err)
	}
	if d, raw := s.doc(t, false); len(d.State.Extras) != 0 || d.Summary == nil || len(d.Summary.Extras) != 0 || len(d.Summary.LevelChanges) != 2 || d.Summary.LevelChanges[1].By != away.ByAgent {
		t.Fatalf("after an agent lowered it = %s", raw)
	}
}

func TestStudioAwayServesTheTelegramCountsOnlyWhenThereAreSome(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t)
	if _, raw := s.doc(t, false); strings.Contains(string(raw), `"forwardsFailed"`) || strings.Contains(string(raw), `"forwardFailedAt"`) || strings.Contains(string(raw), `"forwardsFolded"`) || strings.Contains(string(raw), `"foldedToDigest"`) {
		t.Fatalf("an absence with no Telegram counts = %s", raw)
	}
	at := awayNow().UTC()
	if _, err := away.Update(s.awayDir, func(cur *away.Record, _ bool) (away.Change, error) {
		next := away.NoteForwardFailed(away.NoteForwardFailed(*cur, at), at)
		next.Forwards.Folded = 3
		return away.Change{Next: &next}, nil
	}); err != nil {
		t.Fatal(err)
	}
	d, raw := s.doc(t, false)
	if d.Summary == nil || d.Summary.ForwardsFailed != 2 || !d.Summary.ForwardFailedAt.Equal(at) || d.Summary.ForwardsFolded != 3 || strings.Contains(string(raw), `"foldedToDigest"`) {
		t.Fatalf("Telegram counts = %s", raw)
	}
}

func TestStudioNamesTheDeviceOnlyWithIdentifiers(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	nameDevice(t, "example-laptop")
	awayDevice = deviceName
	if conf := s.run(t, studioAwayStart); conf.Result.Outcome != "done" {
		t.Fatalf("start = %+v", conf.Result)
	}
	const field = `"device":"example-laptop"`
	snapshot := func(query string) string {
		t.Helper()
		rec := s.w.request(http.MethodGet, studioSnapshotPath+query, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("snapshot%s = %d", query, rec.Code)
		}
		studioValidateServed(t, "snapshot", rec.Body.Bytes())
		return rec.Body.String()
	}
	if got := snapshot("?identifiers=1"); !strings.Contains(got, field) {
		t.Errorf("the snapshot with identifiers does not name the device: %s", clip(got, 300))
	}
	if doc, raw := s.doc(t, true); doc.Summary == nil || doc.Summary.Device != "example-laptop" {
		t.Errorf("the away summary with identifiers does not name the device: %s", raw)
	}
	_, masked := s.doc(t, false)
	for name, body := range map[string]string{
		"snapshot": snapshot(""), "snapshot with identifiers=0": snapshot("?identifiers=0"), "away document": string(masked),
		"Studio page": s.w.request(http.MethodGet, "studio/", "", nil).Body.String(),
	} {
		if body == "" || strings.Contains(body, "example-laptop") {
			t.Errorf("the %s without identifiers is empty or names the device: %s", name, clip(body, 300))
		}
	}
	for _, args := range [][]string{{"away", "summary", "--json"}, {"back", "--json"}} {
		if code, out, errs := s.cmd(args...); code != exitOK || !strings.Contains(out, `"device": "example-laptop"`) {
			t.Errorf("%v = %d %s %s", args, code, out, errs)
		}
	}
	nameDevice(t, "")
	awayDevice = deviceName
	s.w.h.studio.forget()
	if got := snapshot("?identifiers=1"); strings.Contains(got, `"device":`) {
		t.Errorf("an unknown device is not left out: %s", clip(got, 300))
	}
	if doc, raw := s.doc(t, true); doc.Summary == nil || strings.Contains(string(raw), `"device":`) {
		t.Errorf("an unknown device is not left out of the away summary: %s", raw)
	}
}
