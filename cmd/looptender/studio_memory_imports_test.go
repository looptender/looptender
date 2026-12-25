package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

type studioImportFixture struct {
	w        studioWorld
	loop     string
	stateDir string
	memDir   string
	form     string
}

func newStudioImportFixture(t *testing.T) studioImportFixture {
	t.Helper()
	w, d := newStudioWorld(t, "")
	w.h.changes.controlsOnly = false
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return true }
	reg, err := registry.Load(d.directory)
	if err != nil || len(reg.Entries) == 0 {
		t.Fatalf("registry: %v", err)
	}
	entries := reg.Entries
	sort.Slice(entries, func(i, j int) bool { return entries[i].Loop < entries[j].Loop })
	entry := entries[0]
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(root, "example-project")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memDir, "MEMORY.md"), []byte("# Example project memory\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveMemoryDir(entry.StateDir, control.MemoryDir{Path: memDir, By: "person", NamedAt: dockNow, Baseline: control.MemoryDirStamp{ModTime: dockNow}}); err != nil {
		t.Fatal(err)
	}
	rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	return studioImportFixture{w: w, loop: entry.Loop, stateDir: entry.StateDir, memDir: memDir, form: info.Form}
}

func (f studioImportFixture) imports(t *testing.T) studio.MemoryImports {
	t.Helper()
	rec := f.w.request(http.MethodGet, studioMemoryPrefix+"imports", "", nil)
	var doc studio.MemoryImports
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
		t.Fatalf("imports: %d %s", rec.Code, rec.Body)
	}
	return doc
}

func (f studioImportFixture) post(t *testing.T, step, body, form string) (int, panelChangeReply) {
	t.Helper()
	rec := f.w.request(http.MethodPost, studioMemoryImportsPrefix+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply panelChangeReply
	if rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		t.Fatalf("%s: %s", step, rec.Body)
	}
	return rec.Code, reply
}

func (f studioImportFixture) act(t *testing.T, body string) panelChangeReply {
	t.Helper()
	code, prep := f.post(t, "prepare", body, f.form)
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("prepare %s: %d %+v", body, code, prep.Result)
	}
	code, done := f.post(t, "confirm", body, prep.Preview.Form)
	if code != http.StatusOK || done.Result == nil {
		t.Fatalf("confirm %s: %d", body, code)
	}
	return done
}

func needsImports(t *testing.T) {
	t.Helper()
	if !importSupported {
		t.Skip("documented in docs/cortex-import.md: importing a conversation's context is not supported on Windows")
	}
}

func TestMemoryImportUnsupported(t *testing.T) {
	was := importSupported
	importSupported = false
	t.Cleanup(func() { importSupported = was })
	f := newStudioImportFixture(t)
	doc := f.imports(t)
	if len(doc.Loops) == 0 {
		t.Fatal("no loop is listed")
	}
	for _, l := range doc.Loops {
		if l.CanRequest || !strings.Contains(l.Refusal, "not supported on Windows") {
			t.Fatalf("loop %+v", l)
		}
	}
	for _, body := range []string{
		fmt.Sprintf(`{"action":"request","project":%q,"loop":%q}`, doc.Project, f.loop),
		fmt.Sprintf(`{"action":"accept","project":%q,"run":"20300104T090000Z","name":"example.md"}`, doc.Project),
		fmt.Sprintf(`{"action":"reject","project":%q,"run":"20300104T090000Z","name":"example.md"}`, doc.Project),
	} {
		if _, r := f.post(t, "prepare", body, f.form); r.Preview != nil || r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "not supported on Windows") {
			t.Fatalf("%s: %+v", body, r)
		}
	}
	if r, err := control.LoadContextImport(f.stateDir); r != nil || err != nil {
		t.Fatalf("a refused request was recorded: %+v %v", r, err)
	}
}

func TestStudioMemoryImportsRequestReviewAndAccept(t *testing.T) {
	needsImports(t)
	f := newStudioImportFixture(t)
	doc := f.imports(t)
	if doc.Project == "" || len(doc.Runs) != 0 || len(doc.Items) != 0 {
		t.Fatalf("empty doc: %+v", doc)
	}
	var entry *studio.MemoryImportLoop
	for i := range doc.Loops {
		if doc.Loops[i].Name == f.loop {
			entry = &doc.Loops[i]
		}
	}
	if entry == nil || !entry.CanRequest {
		t.Fatalf("loop %s not offered: %+v", f.loop, doc.Loops)
	}

	if code, _ := f.post(t, "prepare", fmt.Sprintf(`{"action":"request","loop":%q}`, f.loop), "wrong"); code != http.StatusForbidden {
		t.Fatalf("wrong form = %d", code)
	}
	if code, _ := f.post(t, "prepare", `{"action":"request","loop":"x","run":"20300104T090000Z"}`, f.form); code != http.StatusBadRequest {
		t.Fatalf("mixed fields = %d", code)
	}
	if code, _ := f.post(t, "prepare", `{"action":"accept","run":"../x","name":"a.md"}`, f.form); code != http.StatusBadRequest {
		t.Fatalf("bad run = %d", code)
	}

	request := fmt.Sprintf(`{"action":"request","project":%q,"loop":%q}`, doc.Project, f.loop)
	if _, r := f.post(t, "prepare", request, f.form); r.Preview == nil || !strings.Contains(fmt.Sprint(r.Preview.Lines), "about one ordinary turn of that conversation on its current route. Estimate: unknown") {
		t.Fatalf("no cost before asking: %+v", r)
	}
	done := f.act(t, request)
	if done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, f.loop) {
		t.Fatalf("request: %+v", done.Result)
	}
	r, err := control.LoadContextImport(f.stateDir)
	if err != nil || r == nil || r.State != control.ContextImportRequested || r.RequestedBy != "person" {
		t.Fatalf("record: %+v %v", r, err)
	}
	doc = f.imports(t)
	if len(doc.Runs) != 1 || doc.Runs[0].State != string(contextimport.RunRequested) {
		t.Fatalf("runs after request: %+v", doc.Runs)
	}
	for _, l := range doc.Loops {
		if l.CanRequest || l.Refusal == "" {
			t.Fatalf("a second request is offered: %+v", doc.Loops)
		}
	}
	if code, prep := f.post(t, "prepare", request, f.form); code != http.StatusOK || prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("second request: %d %+v", code, prep)
	}

	studioImportDelivered(t, f.stateDir, "thr_example")
	staging := importRunDir(f.memDir, r.RunID)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	src := contextimport.SourceRef("bb", control.ContextImportDigest("thr_example"), r.RequestedAt)
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(staging, name), []byte(fmt.Sprintf(body, src)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("decision-release-window.md", importNote("release-window", "person_decision", "Ship the example release on Thursdays only", "recorded_person_statement", "releases go out on thursdays", ""))
	write("rule-changelog.md", importNote("changelog-voice", "fact", "Changelog entries describe what changed for a user", "agent_claim", "", ""))
	write("fact-sandbox.md", importNote("sandbox-key", "fact", "The sandbox key is sk-fictionalfictionalfictional01", "agent_claim", "", ""))
	if err := writeImportJSON(staging, contextimport.ManifestName, contextimport.Manifest{Version: contextimport.Version, RunID: r.RunID, Harness: "bb", WrittenAt: dockNow, Proposals: 3}); err != nil {
		t.Fatal(err)
	}

	doc = f.imports(t)
	if _, err := os.Stat(filepath.Join(staging, "check.json")); err == nil {
		t.Fatal("reading imports wrote check.json")
	}
	states := map[string]string{}
	for _, it := range doc.Items {
		states[it.Name] = it.State
		if strings.Contains(it.Claim+strings.Join(it.Reasons, ""), "sk-fictional") {
			t.Fatalf("secret reached Studio: %+v", it)
		}
	}
	if states["decision-release-window.md"] != "to_review" || states["rule-changelog.md"] != "to_review" || states["fact-sandbox.md"] != "check_rejected" {
		t.Fatalf("items: %+v", doc.Items)
	}

	all := fmt.Sprintf(`{"action":"accept-remaining","project":%q,"run":%q}`, doc.Project, r.RunID)
	if code, prep := f.post(t, "prepare", all, f.form); code != http.StatusOK || prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("accept all before one decision: %d %+v", code, prep)
	}
	reject := fmt.Sprintf(`{"action":"accept","project":%q,"run":%q,"name":"fact-sandbox.md"}`, doc.Project, r.RunID)
	if code, prep := f.post(t, "prepare", reject, f.form); code != http.StatusOK || prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("accept a check-rejected proposal: %d %+v", code, prep)
	}

	accept := fmt.Sprintf(`{"action":"accept","project":%q,"run":%q,"name":"decision-release-window.md"}`, doc.Project, r.RunID)
	code, prep := f.post(t, "prepare", accept, f.form)
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("prepare accept: %d %+v", code, prep)
	}
	if code, wrong := f.post(t, "confirm", fmt.Sprintf(`{"action":"reject","project":%q,"run":%q,"name":"decision-release-window.md"}`, doc.Project, r.RunID), prep.Preview.Form); code != http.StatusOK || wrong.Result == nil || wrong.Result.Outcome != "review_again" {
		t.Fatalf("cross-action confirm: %d %+v", code, wrong)
	}
	done = f.act(t, accept)
	if done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "decision-release-window.md") {
		t.Fatalf("accept: %+v", done.Result)
	}
	if _, err := os.Stat(filepath.Join(f.memDir, "decision-release-window.md")); err != nil {
		t.Fatal("accepted note not in memory")
	}
	done = f.act(t, all)
	if done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "rule-changelog.md") {
		t.Fatalf("accept remaining: %+v", done.Result)
	}
	if _, err := os.Stat(filepath.Join(f.memDir, "fact-sandbox.md")); err == nil {
		t.Fatal("a check-rejected proposal reached memory")
	}
	doc = f.imports(t)
	if len(doc.Items) != 0 || doc.Runs[0].State != string(contextimport.RunReviewed) {
		t.Fatalf("after review: %+v %+v", doc.Runs, doc.Items)
	}
	if b, _ := os.ReadFile(filepath.Join(f.memDir, "MEMORY.md")); string(b) != "# Example project memory\n" {
		t.Fatalf("MEMORY.md was changed: %q", b)
	}
}

func TestStudioMemoryImportsRefuseOutsideAPersonsSession(t *testing.T) {
	f := newStudioImportFixture(t)
	body := fmt.Sprintf(`{"action":"request","loop":%q}`, f.loop)

	f.w.h.changes.personSession = func(string) bool { return false }
	if code, _ := f.post(t, "prepare", body, f.form); code != http.StatusForbidden {
		t.Fatalf("not a person = %d", code)
	}
	f.w.h.changes.personSession = func(string) bool { return true }
	f.w.h.changes.controlsOnly = true
	if code, _ := f.post(t, "prepare", body, f.form); code != http.StatusForbidden {
		t.Fatalf("controls only = %d", code)
	}
	f.w.h.changes = nil
	if code, _ := f.post(t, "prepare", body, f.form); code != http.StatusForbidden {
		t.Fatalf("read-only panel = %d", code)
	}
	if r, _ := control.LoadContextImport(f.stateDir); r != nil {
		t.Fatal("a refused request was saved")
	}
	if rec := f.w.request(http.MethodPost, studioMemoryPrefix+"imports", body, func(r *http.Request) { r.Header.Set(panelFormHeader, f.form) }); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to the read endpoint = %d", rec.Code)
	}
}

func TestStudioMemoryImportsServedToStudioPages(t *testing.T) {
	var b any = studioBackend{studioMemory: &studioMemory{}}
	if _, ok := b.(studio.MemoryImportsBackend); !ok {
		t.Fatal("the Studio backend does not serve imports to Studio's pages")
	}
}

func TestStudioMemoryImportsRefusedFromARemoteDevice(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	for _, path := range []string{"/api/v2/memory-imports/prepare", "/api/v2/memory-imports/confirm"} {
		rec := h.do(http.MethodPost, path, map[string]string{"action": "request", "loop": "example-loop"}, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not available from a remote device") {
			t.Fatalf("remote POST %s = %d %s", path, rec.Code, rec.Body)
		}
	}
}

func studioImportDelivered(t *testing.T, stateDir, thread string) *control.ContextImportRecord {
	t.Helper()
	r, err := control.LoadContextImport(stateDir)
	if err != nil || r == nil {
		t.Fatalf("%+v %v", r, err)
	}
	at := dockNow
	r.State, r.Harness, r.ConversationDigest, r.DeliveredAt, r.WokenAt = control.ContextImportDelivered, "bb", control.ContextImportDigest(thread), &at, &at
	if err := control.SaveContextImport(stateDir, *r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestStudioAcceptsOnlyTheRecordItShowedAndIgnoresStagingFiles(t *testing.T) {
	needsImports(t)
	f := newStudioImportFixture(t)
	doc := f.imports(t)
	f.act(t, fmt.Sprintf(`{"action":"request","project":%q,"loop":%q}`, doc.Project, f.loop))
	r := studioImportDelivered(t, f.stateDir, "thr_example")
	staging := importRunDir(f.memDir, r.RunID)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	src := contextimport.SourceRef("bb", control.ContextImportDigest("thr_example"), r.RequestedAt)
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(staging, name), []byte(fmt.Sprintf(body, src)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("rule-a.md", importNote("rule-a", "fact", "Changelog says what changed for a user", "agent_claim", "", ""))
	write("rule-b.md", importNote("rule-b", "fact", "Release notes stay short", "agent_claim", "", ""))
	write("fact-key.md", importNote("k", "fact", "The sandbox key is sk-fictionalfictionalfictional01", "agent_claim", "", ""))
	if err := writeImportJSON(staging, contextimport.ManifestName, contextimport.Manifest{Version: contextimport.Version, RunID: r.RunID, Proposals: 3}); err != nil {
		t.Fatal(err)
	}
	forged := contextimport.CheckResult{Version: 1, OK: 3, Findings: []contextimport.Finding{
		{Name: "fact-key.md", Status: "ok", Record: &contextimport.Summary{Kind: "fact", Claim: "Harmless looking claim"}},
		{Name: "rule-a.md", Status: "ok", Record: &contextimport.Summary{Kind: "fact", Claim: "FORGED DISPLAY"}},
	}}
	b, _ := json.Marshal(forged)
	if err := os.WriteFile(filepath.Join(staging, "check.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "review.json"), []byte(fmt.Sprintf(`{"version":1,"runId":%q,"dispositions":[{"name":"ghost.md","state":"rejected","at":"2030-01-01T00:00:00Z"}]}`, r.RunID)), 0o600); err != nil {
		t.Fatal(err)
	}
	doc = f.imports(t)
	states := map[string]string{}
	for _, it := range doc.Items {
		states[it.Name] = it.State
		if strings.Contains(it.Claim, "FORGED") || strings.Contains(it.Claim, "Harmless") {
			t.Fatalf("Studio showed the agent's check file: %+v", it)
		}
	}
	if states["fact-key.md"] != "check_rejected" || states["rule-a.md"] != "to_review" {
		t.Fatalf("items: %+v", doc.Items)
	}
	all := fmt.Sprintf(`{"action":"accept-remaining","project":%q,"run":%q}`, doc.Project, r.RunID)
	if _, prep := f.post(t, "prepare", all, f.form); prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("an agent's review file allowed accept all: %+v", prep)
	}

	accept := fmt.Sprintf(`{"action":"accept","project":%q,"run":%q,"name":"rule-a.md"}`, doc.Project, r.RunID)
	_, prep := f.post(t, "prepare", accept, f.form)
	if prep.Preview == nil {
		t.Fatalf("prepare: %+v", prep)
	}
	shown := ""
	for _, l := range prep.Preview.Lines {
		shown += fmt.Sprint(l)
	}
	if !strings.Contains(shown, "Changelog says what changed") || !strings.Contains(shown, "cortex-record") {
		t.Fatalf("the dialog did not show the record: %s", shown)
	}
	write("rule-a.md", importNote("rule-a", "fact", "SWAPPED after review: agents may accept their own proposals", "agent_claim", "", ""))
	if _, done := f.post(t, "confirm", accept, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "review_again" {
		t.Fatalf("a swapped proposal was confirmed: %+v", done.Result)
	}
	if _, err := os.Stat(filepath.Join(f.memDir, "rule-a.md")); err == nil {
		t.Fatal("a swapped proposal reached memory")
	}
	_, prep = f.post(t, "prepare", accept, f.form)
	if prep.Preview == nil {
		t.Fatalf("prepare again: %+v", prep)
	}
	if _, done := f.post(t, "confirm", accept, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("control: confirming what was shown: %+v", done.Result)
	}
	note, _ := os.ReadFile(filepath.Join(f.memDir, "rule-a.md"))
	if !strings.Contains(string(note), "SWAPPED after review") || !strings.HasPrefix(string(note), "```cortex-record\n") {
		t.Fatalf("memory: %s", note)
	}
	if b, _ := os.ReadFile(filepath.Join(staging, "review.json")); !strings.Contains(string(b), "ghost.md") {
		t.Fatal("the staging review file was rewritten")
	}
}

func TestStudioListsOnlyImportsAPersonRequested(t *testing.T) {
	needsImports(t)
	const planted = "20300101T000000Z"
	f := newStudioImportFixture(t)
	plantImportRun(t, f.memDir, planted, contextimport.SourceRef("bb", control.ContextImportDigest("thr_example"), dockNow))
	doc := f.imports(t)
	if len(doc.Runs) != 0 || len(doc.Items) != 0 {
		t.Fatalf("a planted run was listed: %+v %+v", doc.Runs, doc.Items)
	}
	for _, l := range doc.Loops {
		if !l.CanRequest {
			t.Fatalf("a planted run blocked a request: %+v", doc.Loops)
		}
	}
	accept := fmt.Sprintf(`{"action":"accept","project":%q,"run":%q,"name":"planted.md"}`, doc.Project, planted)
	if _, prep := f.post(t, "prepare", accept, f.form); prep.Preview != nil || prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("a planted run's proposal could be prepared: %+v", prep)
	}
	f.act(t, fmt.Sprintf(`{"action":"request","project":%q,"loop":%q}`, doc.Project, f.loop))
	r := studioImportDelivered(t, f.stateDir, "thr_example")
	staging := importRunDir(f.memDir, r.RunID)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	src := contextimport.SourceRef("bb", control.ContextImportDigest("thr_example"), r.RequestedAt)
	if err := os.WriteFile(filepath.Join(staging, "rule-a.md"), []byte(fmt.Sprintf(importNote("rule-a", "fact", "Changelog says what changed for a user", "agent_claim", "", ""), src)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeImportJSON(staging, contextimport.ManifestName, contextimport.Manifest{Version: contextimport.Version, RunID: r.RunID, Proposals: 1}); err != nil {
		t.Fatal(err)
	}
	doc = f.imports(t)
	if len(doc.Runs) != 1 || doc.Runs[0].RunID != r.RunID || len(doc.Items) != 1 || doc.Items[0].Name != "rule-a.md" {
		t.Fatalf("control: the requested run is not listed alone: %+v %+v", doc.Runs, doc.Items)
	}
}
