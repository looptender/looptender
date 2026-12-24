package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/state"
)

func studioFloat(v float64) *float64 { return &v }

func TestStudioSnapshotProjection(t *testing.T) {
	now := dockNow
	used, max := int64(141), int64(200)
	exhausts := now.Add(4 * time.Hour)
	resets := now.Add(48 * time.Hour)
	r := dockReport{ReadAt: now, Complete: true,
		NeedsYou: []dockNeed{{Kind: "waiting", Waiting: "asked", By: "agent", Key: "l000000000001", Loop: "Example API", Reason: "Its own thread asked for a person", Since: &now}},
		Loops: []dockLoop{
			{Key: "l000000000001", Name: "example-api-old-name", Naming: &loopNaming{DisplayName: "Example API", NameSource: "display_name", Project: "example-api"}, State: "waiting_for_you", Phrase: "Waiting for you",
				Detail: "detail", Waiting: &dockWaiting{Reason: "Its own thread asked for a person"}, Can: []string{"resume", "stop", "build_replace"},
				Limits: []dockLimit{{Label: "Messages sent", Used: &used, Max: &max}}, Supervisor: "answering", Provider: "claude-code", Model: "claude-opus-5-5",
				Lanes:     dockLanes{Availability: "available", Lanes: []dockLane{{Number: 1, State: "working", Phrase: "Working", Title: "docs page"}, {Number: 2, State: "failed", Phrase: "Failed"}}},
				UsageBurn: &usageBurnView{Words: "At this rate the weekly window is used up in about 4 h, before it resets."}},
			{Key: "l000000000002", Name: "example-docs", State: "supervising", Phrase: "Supervising", Can: []string{"pause", "stop"},
				Limits: []dockLimit{{Label: "Messages sent", Max: &max, Unknown: true}}},
			{Key: "l000000000003", Name: "example-old", State: "off", Inactive: true},
			{Key: "l000000000004", Name: "example-gone", State: "archived", Archived: &archiveView{}},
		},
		AccountUse: []accountuse.AccountUse{
			{Handle: "h1", Label: "claude-a", Provider: "claude-code", QuotaState: "reported", Freshness: "fresh", ReadAt: &now,
				Loops:   []accountuse.LoopUse{{Loop: "example-api-old-name", Basis: "stated"}, {Loop: "example-docs", Basis: "unknown"}},
				Warning: &accountuse.SharedWarning{Text: "2 loops share this window"},
				Windows: []accountuse.WindowUse{{Name: "week", Kind: "weekly", UsedPercent: 38, RemainingPercent: 62, ResetsAt: &resets,
					Projection: accountuse.WindowProjection{State: "projected", PercentPerHour: studioFloat(9), ExhaustsAt: &exhausts, BeforeReset: true}}}},
			{Handle: "h2", Label: "grok-a", Provider: "cursor", QuotaState: "unavailable", Windows: []accountuse.WindowUse{{Name: "week", UsedPercent: 0}}},
		},
	}
	s := buildStudioSnapshot(r, "v0.5.0")
	want := studioSummary{Loops: 2, Working: 1, NeedsYou: 1, AtLimit: 0, Lanes: 2, Inactive: 1, Archived: 1}
	if s.Summary != want {
		t.Errorf("summary %+v, want %+v", s.Summary, want)
	}
	api := s.Loops[0]
	if api.InternalName != "example-api-old-name" || api.Project != "" || api.NameSource != "display_name" {
		t.Errorf("naming = %q %q %q, want the internal name and name source, and no project while identifiers are off", api.InternalName, api.Project, api.NameSource)
	}
	withIDs := r
	withIDs.Identifiers = true
	if p := buildStudioSnapshot(withIDs, "v0.5.0").Loops[0].Project; p != "example-api" {
		t.Errorf("project with identifiers on = %q, want example-api", p)
	}
	if docs := s.Loops[1]; docs.InternalName != "example-docs" || docs.NameSource != "slug" || docs.Project != "" {
		t.Errorf("unnamed loop naming = %+v", docs)
	}
	if api.Name != "Example API" || api.Reason != "Its own thread asked for a person" || api.Sends == nil || api.Sends.Used != 141 || api.Sends.Max != 200 {
		t.Errorf("loop: %+v", api)
	}
	if api.Account != "claude-a" || api.UsageBurn == "" || api.Lanes.Usage != "not_reported" || len(api.Lanes.Items) != 2 {
		t.Errorf("loop usage: %+v", api)
	}
	if strings.Join(api.Can, ",") != "resume,stop" {
		t.Errorf("only schema-1 actions are offered: %v", api.Can)
	}
	if docs := s.Loops[1]; docs.Sends != nil || docs.Account != "" || docs.Lanes.Availability != "none" {
		t.Errorf("unknown evidence must be absent, not zero: %+v", docs)
	}
	if n := s.NeedsYou[0]; strings.Join(n.Actions, ",") != "resume,stop" || n.Loop != "Example API" {
		t.Errorf("need: %+v", n)
	}
	a := s.Accounts.Items[0]
	if a.Warning == "" || strings.Join(a.Loops, ",") != "example-api-old-name" {
		t.Errorf("account: %+v", a)
	}
	w := a.Windows[0]
	if w.UsedPercent == nil || *w.UsedPercent != 38 || w.Burn.State != "projected" || w.Burn.PercentPerHour == nil || *w.Burn.PercentPerHour != 9 || !w.Burn.BeforeReset || w.Burn.ExhaustsAt == nil {
		t.Errorf("window: %+v", w)
	}
	if g := s.Accounts.Items[1].Windows[0]; g.UsedPercent != nil || g.Burn.State != "unavailable" {
		t.Errorf("an unreported reading shows no percentage: %+v", g)
	}
	body, _ := json.Marshal(s)
	for _, bad := range []string{"loop_", "/private", "note"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("snapshot carries %q: %s", bad, body)
		}
	}
	if empty := buildStudioSnapshot(dockReport{ReadAt: now}, ""); empty.Accounts.State != "unavailable" || empty.Loops == nil || empty.NeedsYou == nil {
		t.Errorf("empty report: %+v", empty)
	}
}

func TestStudioSnapshotNamesProvidersAndLanes(t *testing.T) {
	r := dockReport{ReadAt: dockNow, Complete: true,
		Loops: []dockLoop{
			{Key: "l000000000001", Name: "example-held", State: "paused", Provider: "cursor",
				Lanes: dockLanes{Availability: "before_hold", Lanes: []dockLane{{Number: 1, State: "failed", Phrase: "Had failed", TitleEvidence: "withheld"}}}},
			{Key: "l000000000002", Name: "example-live", State: "supervising", Provider: "antigravity",
				Lanes: dockLanes{Availability: "current", Lanes: []dockLane{{Number: 1, State: "working", Phrase: "Working"}}}},
			{Key: "l000000000003", Name: "example-unread", State: "supervising", Lanes: dockLanes{Availability: "unknown"}},
		},
		AccountUse: []accountuse.AccountUse{
			{Label: "Cursor", Provider: "cursor", QuotaState: "unavailable", Loops: []accountuse.LoopUse{{Loop: "example-held", Basis: "stated"}}},
			{Label: "example-razor", Provider: "antigravity", QuotaState: "unavailable"},
			{Label: "Cursor work", Provider: "cursor", QuotaState: "unavailable"},
		},
	}
	s := buildStudioSnapshot(r, "")
	names := []string{}
	for _, a := range s.Accounts.Items {
		names = append(names, a.Label+"/"+a.ProviderName)
	}
	if got := strings.Join(names, ","); got != "Grok Build/Grok Build,example-razor/Antigravity,Cursor work/Grok Build" {
		t.Errorf("accounts: %s", got)
	}
	held, live, unread := s.Loops[0], s.Loops[1], s.Loops[2]
	if held.Account != "Grok Build" || held.ProviderName != "Grok Build" || live.ProviderName != "Antigravity" || live.Account != "example-razor" {
		t.Errorf("loop names: %+v %+v", held, live)
	}
	if got := strings.Join(s.Accounts.Items[1].Loops, ","); got != "example-live" {
		t.Errorf("sole antigravity account loops: %q", got)
	}
	if held.Lanes.Availability != "stale" || live.Lanes.Availability != "available" || unread.Lanes.Availability != "unavailable" {
		t.Errorf("availability: %q %q %q", held.Lanes.Availability, live.Lanes.Availability, unread.Lanes.Availability)
	}
	lane := held.Lanes.Items[0]
	if lane.Title != "" || !strings.Contains(lane.Reason, "before this loop was held") {
		t.Errorf("held lane: %+v", lane)
	}
	if w := live.Lanes.Items[0]; w.Reason != "" || w.Title != "" {
		t.Errorf("working lane: %+v", w)
	}
	body, _ := json.Marshal(s)
	if strings.Contains(string(body), "withheld") {
		t.Errorf("title evidence leaked: %s", body)
	}
}

type studioWorld struct {
	h       *panelHandler
	session string
	port    int
}

func newStudioWorld(t *testing.T, studioDir string) (studioWorld, *dockReader) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	d, _ := clientReviewWorld(t)
	const port = 54329
	state, err := newPanelState(port, time.Hour, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	state.filesServed = studioDir != ""
	session, _ := state.newSession()
	h := &panelHandler{state: state, guard: newDockGuard(port), page: newDockServer(port, state, d)}
	if h.changes, err = newPanelChanges(context.Background(), d.directory, d, dockNow, func() time.Time { return dockNow }); err != nil {
		t.Fatal(err)
	}
	h.changes.controlsOnly = true
	h.changes.personSession = state.personSession
	if h.studio, err = newStudioAPI(d, dockMinRefresh, studioDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.studio.close)
	h.studio.mount(h)
	return studioWorld{h: h, session: session, port: port}, d
}

func (w studioWorld) request(method, rest, body string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:54329"+w.h.state.pagePath()+rest, strings.NewReader(body))
	r.Host = "127.0.0.1:54329"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "same-origin")
	r.Header.Set("Sec-Fetch-Dest", "empty")
	if method == http.MethodPost {
		r.Header.Set("Origin", "http://127.0.0.1:54329")
		r.Header.Set("Content-Type", "application/json")
	}
	r.AddCookie(&http.Cookie{Name: panelCookieName, Value: w.session})
	if mutate != nil {
		mutate(r)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	return rec
}

func (w studioWorld) mustGet(t *testing.T, path string) []byte {
	t.Helper()
	rec := w.request(http.MethodGet, path, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func TestStudioAPIGuardsAndChanges(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Changes != "controls" || info.Form == "" || info.Person {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	rec = w.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || snap.SchemaVersion != studioSchemaVersion || len(snap.Loops) == 0 {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
	for name, mutate := range map[string]func(*http.Request){
		"cross-site":   func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"foreign host": func(r *http.Request) { r.Host = "example.com" },
		"no session":   func(r *http.Request) { r.Header.Del("Cookie") },
	} {
		if rec := w.request(http.MethodGet, studioSnapshotPath, "", mutate); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	var key string
	for _, l := range snap.Loops {
		for _, a := range l.Can {
			if a == "pause" && key == "" {
				key = l.Key
			}
		}
	}
	if key == "" {
		t.Fatal("no loop can be paused in the fixture")
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"grant"}`, withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Errorf("an action schema 1 does not offer: %d", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"pause"}`, withForm("wrong")); rec.Code != http.StatusForbidden {
		t.Errorf("wrong form value: %d", rec.Code)
	}
	rec = w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"pause"}`, withForm(info.Form))
	var reply panelChangeReply
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil || reply.Preview.Form == "" {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
	}
	rec = w.request(http.MethodPost, studioLoopsPrefix+key+"/confirm", `{"action":"pause"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"resume"}`, withForm(info.Form)); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not opened by a person") {
		t.Errorf("resume from a session no person opened: %d %s", rec.Code, rec.Body)
	}
}

func TestStudioPageStaysInsideItsDirectory(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"index.html": "<p>studio</p>", "app.js": "export {}", ".env": "hidden"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Skip("no symlinks here")
	}
	w, _ := newStudioWorld(t, dir)
	if rec := w.request(http.MethodGet, "studio/", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "studio") {
		t.Errorf("index: %d %s", rec.Code, rec.Body)
	}
	if rec := w.request(http.MethodGet, "studio/app.js", "", nil); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Errorf("script: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := w.request(http.MethodGet, "studio/app.js", "", nil); rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("Studio's files carry the panel's security headers")
	}
	for _, p := range []string{"studio/.env", "studio/link.txt", "studio/../../secret.txt", "studio/missing.js"} {
		if rec := w.request(http.MethodGet, p, "", nil); rec.Code == 200 || strings.Contains(rec.Body.String(), "outside") || strings.Contains(rec.Body.String(), "hidden") {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body)
		}
	}
	none, _ := newStudioWorld(t, "")
	if rec := none.request(http.MethodGet, "studio/", "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("embedded Studio without a directory: %d %s", rec.Code, rec.Header())
	}
}

func TestStudioEventsSendTheSnapshotFirst(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := ioPipe()
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:54329"+w.h.state.pagePath()+studioEventsPath, nil).WithContext(ctx)
	r.Host = "127.0.0.1:54329"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.AddCookie(&http.Cookie{Name: panelCookieName, Value: w.session})
	rec := &studioStreamRecorder{ResponseRecorder: httptest.NewRecorder(), out: pw}
	done := make(chan struct{})
	go func() {
		w.h.ServeHTTP(rec, r)
		_ = pw.Close()
		close(done)
	}()
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 0, 1<<20), dockMaxResponse+1024)
	var event, data string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	cancel()
	go func() {
		for sc.Scan() {
		}
	}()
	<-done
	var snap studioSnapshot
	if event != "snapshot" || json.Unmarshal([]byte(data), &snap) != nil || snap.SchemaVersion != studioSchemaVersion {
		t.Fatalf("first frame: %q %q", event, data)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("content type %q", got)
	}
}

func TestStudioClassicLinkOnlyForEmbeddedPages(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		w, _ := newStudioWorld(t, dir)
		rec := w.request(http.MethodGet, dockServerPath, "", nil)
		var served dockServed
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &served) != nil || served.EmbeddedStudio != (dir == "") {
			t.Fatalf("directory mode %v: unexpected Studio availability (status %d)", dir != "", rec.Code)
		}
	}
}

func TestStudioFilesFromADirectoryNeverActAsAPerson(t *testing.T) {
	prepareResume := func(w studioWorld) (studioInfo, int) {
		rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
		var info studioInfo
		_ = json.Unmarshal(rec.Body.Bytes(), &info)
		snap := w.request(http.MethodGet, studioSnapshotPath, "", nil)
		var sn studioSnapshot
		_ = json.Unmarshal(snap.Body.Bytes(), &sn)
		key := sn.Loops[0].Key
		res := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"resume"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) })
		return info, res.Code
	}
	plain, _ := newStudioWorld(t, "")
	plain.session, _ = plain.h.state.newSessionFor(true)
	if info, code := prepareResume(plain); !info.Person || code == http.StatusForbidden {
		t.Fatalf("a person's session on a panel without Studio files: person %v, resume %d", info.Person, code)
	}
	files, _ := newStudioWorld(t, t.TempDir())
	files.session, _ = files.h.state.newSessionFor(true)
	if info, code := prepareResume(files); info.Person || code != http.StatusForbidden {
		t.Errorf("Studio files from a directory: person %v, resume %d", info.Person, code)
	}
	snap := files.request(http.MethodGet, studioSnapshotPath, "", nil)
	var sn studioSnapshot
	_ = json.Unmarshal(snap.Body.Bytes(), &sn)
	info := studioInfoFor(files.h, files.session)
	for _, l := range sn.Loops {
		if slices.Contains(l.Can, "pause") {
			rec := files.request(http.MethodPost, studioLoopsPrefix+l.Key+"/prepare", `{"action":"pause"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) })
			if rec.Code != 200 {
				t.Errorf("pause still works: %d %s", rec.Code, rec.Body)
			}
			break
		}
	}
}

func TestStudioEventsAreCapped(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	w.h.studio.streams = studioMaxStreams
	if rec := w.request(http.MethodGet, studioEventsPath, "", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("stream over the cap: %d", rec.Code)
	}
}

func TestStudioOpeningKey(t *testing.T) {
	state, err := newPanelState(54330, time.Hour, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := state.mint(studioOpenKey, false); err != nil {
		t.Errorf("studio key refused: %v", err)
	}
	if _, _, err := state.mint("studio/../x", false); err == nil {
		t.Error("a made-up key was accepted")
	}
}

func TestStudioSnapshotSingleAccountProviderAttribution(t *testing.T) {
	r := dockReport{ReadAt: dockNow, Complete: true,
		Loops: []dockLoop{
			{Key: "l000000000001", Name: "coord-b", State: "supervising", Provider: "acp-antigravity"},
			{Key: "l000000000002", Name: "coord-a", State: "supervising", Provider: "acp-antigravity"},
			{Key: "l000000000003", Name: "coord-inactive", State: "off", Provider: "acp-antigravity", Inactive: true},
			{Key: "l000000000004", Name: "coord-archived", State: "archived", Provider: "acp-antigravity", Archived: &archiveView{}},
			{Key: "l000000000005", Name: "coord-claude", State: "supervising", Provider: "claude-code"},
			{Key: "l000000000006", Name: "coord-other", State: "supervising", Provider: "example-other"},
		},
		AccountUse: []accountuse.AccountUse{
			{Handle: "h1", Label: "Example Gamma", Provider: "antigravity", QuotaState: "unavailable"},
			{Handle: "h2", Label: "Claude Alpha", Provider: "claude-code", QuotaState: "unavailable"},
			{Handle: "h3", Label: "Claude Beta", Provider: "claude-code", QuotaState: "unavailable"},
		},
	}
	s := buildStudioSnapshot(r, "")
	if got := strings.Join(s.Accounts.Items[0].Loops, ","); got != "coord-a,coord-b" {
		t.Fatalf("antigravity loops: %q, want coord-a,coord-b", got)
	}
	if len(s.Accounts.Items[1].Loops) != 0 || len(s.Accounts.Items[2].Loops) != 0 {
		t.Fatalf("multi-account provider must not guess: %+v %+v", s.Accounts.Items[1].Loops, s.Accounts.Items[2].Loops)
	}
	byName := map[string]studioLoop{}
	for _, l := range s.Loops {
		byName[l.Name] = l
	}
	if byName["coord-a"].Account != "Example Gamma" || byName["coord-a"].ProviderName != "Antigravity" {
		t.Errorf("coord-a: %+v", byName["coord-a"])
	}
	if byName["coord-inactive"].Account != "" || byName["coord-archived"].Account != "" {
		t.Errorf("inactive/archived must not be attributed: %+v %+v", byName["coord-inactive"], byName["coord-archived"])
	}
	if byName["coord-claude"].Account != "" || byName["coord-other"].Account != "" {
		t.Errorf("ambiguous/unknown provider must not be attributed: %+v %+v", byName["coord-claude"], byName["coord-other"])
	}
}

func TestStudioSnapshotLaneTitlesRespectIdentifiers(t *testing.T) {
	w, d := newStudioWorld(t, "")
	rec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("default snapshot: %d %s", rec.Code, rec.Body)
	}
	var redacted studioSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &redacted); err != nil {
		t.Fatal(err)
	}
	for _, l := range redacted.Loops {
		for _, ln := range l.Lanes.Items {
			if ln.Title != "" {
				t.Errorf("default api/v2/snapshot leaked lane title %q", ln.Title)
			}
		}
	}
	recIDs := w.request(http.MethodGet, studioSnapshotPath+"?identifiers=1", "", nil)
	if recIDs.Code != http.StatusOK {
		t.Fatalf("identifiers snapshot: %d %s", recIDs.Code, recIDs.Body)
	}
	var withIDs studioSnapshot
	if err := json.Unmarshal(recIDs.Body.Bytes(), &withIDs); err != nil {
		t.Fatal(err)
	}
	localRaw, err := studioBackend{api: w.h.studio, handler: w.h}.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("local studio snapshot: %v", err)
	}
	var local studioSnapshot
	if err := json.Unmarshal(localRaw, &local); err != nil {
		t.Fatal(err)
	}
	_ = d
	if len(local.Loops) != len(withIDs.Loops) {
		t.Fatalf("local loops %d != identifiers loops %d", len(local.Loops), len(withIDs.Loops))
	}
	sawWithIDs, sawLocal := false, false
	for _, l := range withIDs.Loops {
		for _, ln := range l.Lanes.Items {
			if ln.Title != "" {
				sawWithIDs = true
			}
		}
	}
	for _, l := range local.Loops {
		for _, ln := range l.Lanes.Items {
			if ln.Title != "" {
				sawLocal = true
			}
		}
	}
	if !sawWithIDs || !sawLocal {
		t.Fatalf("expected non-empty lane titles with identifiers: withIDs=%v local=%v", sawWithIDs, sawLocal)
	}
}

func ioPipe() (*io.PipeReader, *io.PipeWriter) { return io.Pipe() }

type studioStreamRecorder struct {
	*httptest.ResponseRecorder
	out *io.PipeWriter
}

func (s *studioStreamRecorder) Write(b []byte) (int, error) { return s.out.Write(b) }
func (s *studioStreamRecorder) Flush()                      {}

func TestStudioAccountsAntigravityMultiBucketQuota(t *testing.T) {
	now := dockNow
	weekMin := int64(10080)
	fiveMin := int64(300)
	weekReset := now.Add(5 * 24 * time.Hour)
	fiveReset := now.Add(3 * time.Hour)
	retrieved := now.Add(-5 * time.Minute)
	catalog := accounts.File{Entries: []accounts.Entry{{ID: "ag-example", Label: "Example Gamma antigravity", Provider: "antigravity"}}}

	summarize := func(buckets []accounts.QuotaBucket) studioAccount {
		qv := accounts.QuotaView{
			State:       "reported",
			Source:      accounts.AntigravityQuotaSource,
			Freshness:   "provider_unknown",
			RetrievedAt: &retrieved,
			Details:     &accounts.QuotaDetails{Buckets: buckets},
		}
		uses := accountuse.Summarize(catalog, accountuse.QuotaCache{Views: map[string]accounts.QuotaView{"ag-example": qv}}, nil, now)
		snap := buildStudioSnapshot(dockReport{ReadAt: now, Complete: true, AccountUse: uses}, "")
		if len(snap.Accounts.Items) != 1 {
			t.Fatalf("accounts: %+v", snap.Accounts.Items)
		}
		return snap.Accounts.Items[0]
	}

	standardBuckets := []accounts.QuotaBucket{
		{Key: "gemini-weekly", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 17.2, DurationMinutes: &weekMin, ResetsAt: &weekReset}}},
		{Key: "gemini-5h", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 1.2, DurationMinutes: &fiveMin, ResetsAt: &fiveReset}}},
		{Key: "3p-weekly", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 0, DurationMinutes: &weekMin}}},
		{Key: "3p-5h", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 0, DurationMinutes: &fiveMin}}},
	}
	reversedBuckets := []accounts.QuotaBucket{standardBuckets[3], standardBuckets[2], standardBuckets[1], standardBuckets[0]}

	names := func(ws []studioWindow) []string {
		var out []string
		for _, w := range ws {
			out = append(out, w.Name)
		}
		return out
	}
	for _, tc := range []struct {
		name    string
		buckets []accounts.QuotaBucket
	}{
		{"standard_order", standardBuckets},
		{"reversed_order", reversedBuckets},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acct := summarize(tc.buckets)
			if len(acct.Windows) != 4 {
				t.Fatalf("windows=%v, want every family and window kept", names(acct.Windows))
			}
			p, s := acct.Windows[0], acct.Windows[1]
			if p.Name != "Gemini week" || p.UsedPercent == nil || *p.UsedPercent != 17.2 || p.ResetsAt == nil || !p.ResetsAt.Equal(weekReset) {
				t.Fatalf("first=%+v, want Gemini week at 17.2%% leading", p)
			}
			if s.Name != "Gemini 5h" || s.UsedPercent == nil || *s.UsedPercent != 1.2 || s.ResetsAt == nil || !s.ResetsAt.Equal(fiveReset) {
				t.Fatalf("second=%+v, want Gemini 5h at 1.2%%", s)
			}
			rest := names(acct.Windows[2:])
			slices.Sort(rest)
			if !slices.Equal(rest, []string{"Other 5h", "Other week"}) {
				t.Fatalf("other models=%v, want Other 5h and Other week kept apart from Gemini", rest)
			}
		})
	}

	fiveHigher := []accounts.QuotaBucket{
		{Key: "gemini-weekly", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 17.2, DurationMinutes: &weekMin, ResetsAt: &weekReset}}},
		{Key: "gemini-5h", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 45, DurationMinutes: &fiveMin, ResetsAt: &fiveReset}}},
		{Key: "3p-weekly", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 60, DurationMinutes: &weekMin}}},
		{Key: "3p-5h", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 0, DurationMinutes: &fiveMin}}},
	}
	acct := summarize(fiveHigher)
	if got := names(acct.Windows); !slices.Equal(got, []string{"Other week", "Gemini 5h", "Gemini week", "Other 5h"}) {
		t.Fatalf("order=%v, want the tightest window first", got)
	}
}

func TestStudioWindowsAreNamedByWhatTheyAre(t *testing.T) {
	five, week, month := int64(300), int64(10080), int64(43200)
	cases := []struct {
		in   accountuse.WindowUse
		want string
	}{
		{accountuse.WindowUse{Name: "primary", Kind: "five_hour", DurationMinutes: &five}, "5h"},
		{accountuse.WindowUse{Name: "secondary", Kind: "weekly", DurationMinutes: &week}, "Week"},
		{accountuse.WindowUse{Bucket: "seven_day_opus", Name: "primary", Kind: "other", DurationMinutes: &week}, "Opus week"},
		{accountuse.WindowUse{Name: "secondary", Kind: "other", DurationMinutes: &month}, "Month"},
		{accountuse.WindowUse{Name: "daily_tokens", Kind: "other"}, "Daily tokens"},
	}
	for _, tc := range cases {
		if got := studioWindowLabel(tc.in); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.in, got, tc.want)
		}
	}
	got := studioWindowsOf([]accountuse.WindowUse{
		{Name: "primary", Kind: "five_hour", UsedPercent: 12, DurationMinutes: &five},
		{Name: "secondary", Kind: "weekly", UsedPercent: 51, DurationMinutes: &week},
	}, true)
	if len(got) != 2 || got[0].Name != "Week" || got[1].Name != "5h" {
		t.Fatalf("windows=%+v, want Week then 5h", got)
	}
}

func TestStudioLocalWorkShowsLaneTitlesWhileRedactedOmitsThem(t *testing.T) {
	w, d := newStudioWorld(t, "")
	f, err := registry.Load(d.directory)
	if err != nil || len(f.Entries) == 0 {
		t.Fatalf("registry: %v", err)
	}
	var entry registry.Entry
	var checkedAt time.Time
	var childKey string
	for _, e := range f.Entries {
		g, avail := rungraph.Load(e.StateDir)
		if avail == rungraph.Available && g.Waiting != nil && len(g.Waiting.Children) > 0 {
			entry = e
			checkedAt = g.Waiting.CheckedAt
			childKey = g.Waiting.Children[0].Key
			break
		}
	}
	if childKey == "" {
		t.Fatal("fixture has no loop with waiting children")
	}
	if err := state.SaveLaneTitles(entry.StateDir, checkedAt, map[string]string{
		childKey: "Fix quota bucket display",
	}); err != nil {
		t.Fatal(err)
	}
	key := dockKey(entry.ID)

	redactedRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if redactedRec.Code != http.StatusOK {
		t.Fatalf("redacted snapshot: %d %s", redactedRec.Code, redactedRec.Body)
	}
	if strings.Contains(redactedRec.Body.String(), "Fix quota bucket display") || strings.Contains(redactedRec.Body.String(), "organizeKey") {
		t.Fatal("redacted snapshot exposed a lane title or display key")
	}
	var redacted studioSnapshot
	if err := json.Unmarshal(redactedRec.Body.Bytes(), &redacted); err != nil {
		t.Fatal(err)
	}
	foundRedacted := false
	for _, it := range redacted.Work.Items {
		if it.Loop == key {
			if len(it.Lanes) == 0 {
				t.Fatalf("redacted work lanes empty for %s", key)
			}
			for _, ln := range it.Lanes {
				if ln.Name != "Lane "+strings.TrimPrefix(ln.ID, "bb-") {
					t.Fatalf("redacted work lane %+v leaked title/loop", ln)
				}
			}
			foundRedacted = true
		}
	}
	if !foundRedacted {
		t.Fatalf("loop %s missing from redacted work items", key)
	}

	localRec := w.request(http.MethodGet, studioSnapshotPath+"?identifiers=1", "", nil)
	if localRec.Code != http.StatusOK {
		t.Fatalf("local snapshot: %d %s", localRec.Code, localRec.Body)
	}
	var local studioSnapshot
	if err := json.Unmarshal(localRec.Body.Bytes(), &local); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(localRec.Body.String(), childKey) {
		t.Fatal("local snapshot exposed a child reference")
	}
	remote, err := (remoteStudioBackend{api: w.h.studio}).Snapshot(context.Background())
	if err != nil || strings.Contains(string(remote), "organizeKey") {
		t.Fatalf("remote snapshot exposed a key or failed: %v", err)
	}
	cloud, err := cloudSnapshotJSON(d.read(context.Background(), false))
	if err != nil || strings.Contains(string(cloud), "organizeKey") {
		t.Fatalf("cloud snapshot exposed a key or failed: %v", err)
	}
	var selected studioWorkLane
	for _, it := range local.Work.Items {
		if it.Loop == key {
			for _, ln := range it.Lanes {
				if ln.Name == "Fix quota bucket display" {
					selected = ln
				}
			}
		}
	}
	if selected.OrganizeKey == "" || !strings.HasPrefix(selected.ID, "bb-") {
		t.Fatalf("missing titled BB lane with positional id and display key for %s", key)
	}

	pageRec := w.request(http.MethodGet, "studio/work", "", nil)
	if pageRec.Code != http.StatusOK || !strings.Contains(pageRec.Body.String(), "Fix quota bucket display") {
		t.Fatalf("local embedded /studio/work page (%d) did not render real lane title", pageRec.Code)
	}
	overview := w.request(http.MethodGet, "studio/", "", nil)
	if overview.Code != http.StatusOK || !strings.Contains(overview.Body.String(), "work?lane="+selected.ID+"&amp;loop="+key) {
		t.Fatalf("overview missing positional link to %s (%d)", selected.ID, overview.Code)
	}
	detail := w.request(http.MethodGet, "studio/work?lane="+selected.ID+"&loop="+key, "", nil)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "stay in BB") {
		t.Fatalf("missing BB detail for %s (%d)", selected.ID, detail.Code)
	}
}
