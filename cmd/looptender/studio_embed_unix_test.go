//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender-studio/test/contract"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
)

func copyStudioMemoryFixture(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(base, "example-project", "memory")
	src := filepath.Join("testdata", "studio-memory")
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func nameStudioMemory(t *testing.T, registryDir, memory string, loops int) {
	t.Helper()
	f, err := registry.Load(registryDir)
	if err != nil || len(f.Entries) < loops {
		t.Fatalf("registry: %v %d", err, len(f.Entries))
	}
	now := time.Now().UTC()
	for _, e := range f.Entries[:loops] {
		if err := control.SaveMemoryDir(e.StateDir, control.MemoryDir{Path: memory, By: "example-person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStudioEmbeddedInThePanelEndToEnd(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	dir, rec, root := panelServeInProcessMode(t, time.Hour, false, true)
	memory := copyStudioMemoryFixture(t)
	nameStudioMemory(t, filepath.Join(root, "registry"), memory, 1)
	reg, err := registry.Load(filepath.Join(root, "registry"))
	if err != nil || len(reg.Entries) == 0 {
		t.Fatalf("registry: %v", err)
	}
	laneEntry := reg.Entries[0]
	writeStudioLanes(t, laneEntry.StateDir, []nativelane.Lane{{ID: "docs-page", Loop: laneEntry.Loop, Route: "claude-b", Adapter: "claude-code",
		Backend: nativelane.BackendHeadless, Repo: "/private/example/app", Base: "origin/main", Branch: "lt/docs-page", Worktree: "/private/example/wt",
		SpawnedAt: time.Now().UTC().Add(-time.Hour), State: nativelane.Settled, Outcome: "complete", SettledAt: &[]time.Time{time.Now().UTC()}[0]}})
	writeStudioLaneFile(t, laneEntry.StateDir, "docs-page", nativelane.PromptName, "Fictional brief.\n")
	writeStudioLaneFile(t, laneEntry.StateDir, "docs-page", nativelane.ReportName, "Fictional report.\n")
	laneKey := dockKey(laneEntry.ID)
	withPeer(t, true)
	page, cookie := panelSession(t, dir, rec)
	origin := "http://127.0.0.1:" + strconv.Itoa(rec.Port)
	schema, err := contract.Load()
	if err != nil {
		t.Fatal(err)
	}
	get := func(rest string, edit func(*http.Request)) (*http.Response, string) {
		return dockRequest(t, http.MethodGet, page+rest, func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			withCookie(cookie)(r)
			if edit != nil {
				edit(r)
			}
		})
	}
	post := func(rest, body, form string, c *http.Cookie) (*http.Response, string) {
		req, err := http.NewRequest(http.MethodPost, page+rest, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Sec-Fetch-Mode", "same-origin")
		req.Header.Set("Sec-Fetch-Dest", "empty")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(panelFormHeader, form)
		withCookie(c)(req)
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp, string(b)
	}

	resp, body := get("studio/", nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.Contains(body, "Overview") {
		t.Fatalf("Studio overview: %d %s", resp.StatusCode, resp.Header)
	}
	if resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Studio overview headers: %v", resp.Header)
	}
	if resp, _ := dockRequest(t, http.MethodGet, page+"studio/", nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("Studio without a session: %d", resp.StatusCode)
	}
	for path, marker := range map[string]string{
		"studio/?loop=" + laneKey: `class="loop-detail" aria-labelledby="loop-title" data-key="` + laneKey + `"`,
		"studio/accounts":         "<h1>Accounts</h1>",
		"studio/routes":           "<h1>Routes</h1>",
	} {
		resp, body := get(path, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, marker) || len(resp.Cookies()) != 0 {
			t.Errorf("Studio destination %s: wrong page or session changed (status %d)", path, resp.StatusCode)
		}
	}
	if resp, body := get("studio/memory?q=codex", nil); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Keep codex-a as the last route") {
		t.Errorf("Studio memory page: %d", resp.StatusCode)
	}

	documents := map[string]string{
		"memory/index":                         "memoryIndex",
		"memory/recall?q=codex":                "memoryRecall",
		"memory/due":                           "memoryDue",
		"memory/decisions":                     "memoryDecisions",
		"memory/record/route-order-2030-01-03": "memoryRecord",
		"memory/record/calm-by-default":        "memoryRecord",
	}
	bodies := map[string]string{}
	for rest, def := range documents {
		resp, body := get("api/v2/"+rest, nil)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("%s: %d %s", rest, resp.StatusCode, body)
		}
		if err := schema.Validate(def, []byte(body)); err != nil {
			t.Errorf("%s does not match %s: %v", rest, def, err)
		}
		bodies[rest] = body
	}

	var idx studio.MemoryIndex
	_ = json.Unmarshal([]byte(bodies["memory/index"]), &idx)
	if idx.Store.Name != "example-project" || idx.Store.Reach != "loopback" || idx.Store.Records != 6 || len(idx.Entries) != 2 ||
		idx.Entries[0].ID != "calm-by-default" || idx.Entries[1].ID != "notes.preferred-routes" {
		t.Errorf("index: %+v", idx)
	}
	var recall studio.MemoryRecall
	_ = json.Unmarshal([]byte(bodies["memory/recall?q=codex"]), &recall)
	statuses := map[string]string{}
	for _, r := range recall.Results {
		statuses[r.ID] = r.Status
	}
	if statuses["route-order-2030-01-03"] != "current" || statuses["route-order-2030-01-01"] != "superseded" {
		t.Errorf("recall: %+v", recall)
	}
	var due studio.MemoryDue
	_ = json.Unmarshal([]byte(bodies["memory/due"]), &due)
	if len(due.Items) != 2 || due.Items[0].ID != "example-run-reconcile" || due.Items[0].State != "due" ||
		due.Items[1].ID != "example-tag-check" || due.Items[1].State != "upcoming" || due.Items[1].Trigger != "when git tag runs" {
		t.Errorf("due: %+v", due)
	}
	var decisions studio.MemoryDecisions
	_ = json.Unmarshal([]byte(bodies["memory/decisions"]), &decisions)
	if len(decisions.Items) != 1 || decisions.Items[0].ID != "route-order-2030-01-03" {
		t.Errorf("decisions: %+v", decisions)
	}
	var record studio.MemoryRecord
	_ = json.Unmarshal([]byte(bodies["memory/record/route-order-2030-01-03"]), &record)
	if record.Kind != "decision" || record.Words != "codex-a goes last for batch" || record.Provenance.File != "records.md" ||
		!strings.HasPrefix(record.Provenance.Digest, "sha256:") || len(record.Supersedes) != 1 || record.Supersedes[0].ID != "route-order-2030-01-01" {
		t.Errorf("record: %+v", record)
	}
	if strings.Contains(strings.Join([]string{bodies["memory/index"], bodies["memory/record/calm-by-default"]}, ""), memory) {
		t.Error("a memory document carries the store's path")
	}

	for _, rest := range []string{"memory/record/missing", "memory/record/..%2F..%2Fsecret", "memory/record/.hidden", "memory/other"} {
		if resp, _ := get("api/v2/"+rest, nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", rest, resp.StatusCode)
		}
	}

	for rest, def := range map[string]string{
		"snapshot":                                    "snapshot",
		"work/" + laneKey + "/lanes/docs-page":        "laneDoc",
		"work/" + laneKey + "/lanes/docs-page/report": "laneReport",
		"work/" + laneKey + "/lanes/docs-page/events": "laneEventsDoc",
		"schedules": "schedulesDoc",
		"settings":  "settingsDoc",
	} {
		resp, body := get("api/v2/"+rest, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", rest, resp.StatusCode, body)
		}
		if err := schema.Validate(def, []byte(body)); err != nil {
			t.Errorf("%s does not match %s: %v", rest, def, err)
		}
	}
	if resp, body := get("studio/work?loop="+laneKey+"&lane=docs-page&report=1", nil); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Fictional report.") || strings.Contains(body, "Fictional brief.") {
		t.Errorf("Studio work page: %d", resp.StatusCode)
	}
	if resp, _ := get("api/v2/work/"+laneKey+"/lanes/missing", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown lane: %d", resp.StatusCode)
	}

	var info studioInfo
	if resp, body := get("api/v2/", nil); resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &info) != nil || info.Person {
		t.Fatalf("info: %d %s", resp.StatusCode, body)
	}
	for _, rest := range []string{"memory/index", "memory/record/calm-by-default", "memory/due", "work/" + laneKey + "/lanes/docs-page"} {
		if resp, _ := post("api/v2/"+rest, `{"action":"resolve"}`, info.Form, cookie); resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %d", rest, resp.StatusCode)
		}
	}
	if resp, _ := post("studio/", `{}`, info.Form, cookie); resp.StatusCode < 400 {
		t.Errorf("POST to Studio's pages: %d", resp.StatusCode)
	}
	var snap studioSnapshot
	if _, body := get("api/v2/snapshot", nil); json.Unmarshal([]byte(body), &snap) != nil || len(snap.Loops) == 0 {
		t.Fatalf("snapshot: %s", body)
	}
	key := snap.Loops[0].Key
	if resp, body := post("api/v2/loops/"+key+"/prepare", `{"action":"resume"}`, info.Form, cookie); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "not opened by a person") {
		t.Errorf("resume from a session no person opened: %d %s", resp.StatusCode, body)
	}
	withPeer(t, false)
	personPage, personCookie := panelSession(t, dir, rec)
	var personInfo studioInfo
	if _, body := dockRequest(t, http.MethodGet, personPage+"api/v2/", withCookie(personCookie)); json.Unmarshal([]byte(body), &personInfo) != nil || !personInfo.Person {
		t.Fatalf("a person's session: %s", body)
	}
	if resp, body := dockRequest(t, http.MethodGet, personPage+"studio/", withCookie(personCookie)); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Overview") {
		t.Errorf("Studio in a person's session: %d", resp.StatusCode)
	}
	if resp, body := post("api/v2/loops/"+key+"/prepare", `{"action":"resume"}`, personInfo.Form, personCookie); resp.StatusCode == http.StatusForbidden {
		t.Errorf("resume prepare in a person's session: %d %s", resp.StatusCode, body)
	}
	if resp, _ := post("api/v2/loops/"+key+"/prepare", `{"action":"pause"}`, info.Form, nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a change without a session: %d", resp.StatusCode)
	}
	var backend studioBackend
	if _, ok := any(backend).(studio.WorkBackend); !ok {
		t.Error("the in-process backend does not serve lane documents")
	}
	if _, err := backend.Prepare(context.Background(), "", key, json.RawMessage(`{"action":"pause"}`), info.Form); err == nil {
		t.Error("the in-process Prepare carried out a change")
	}
	if _, err := backend.Confirm(context.Background(), "", key, json.RawMessage(`{"action":"pause"}`), info.Form); err == nil {
		t.Error("the in-process Confirm carried out a change")
	}
}

func copyStudioMemoryFixtureNamed(t *testing.T, projectName string) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(base, projectName, "memory")
	src := filepath.Join("testdata", "studio-memory")
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestStudioMemoryMultiProjectSelection(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	root := t.TempDir()
	registryDir := dockScratch(t, root, dockNow)
	m := newStudioMemory(registryDir, nil)
	if _, err := m.MemoryIndex(context.Background()); err == nil || err.Error() != "No memory store is named." {
		t.Errorf("no store: %v", err)
	}
	alphaDir := copyStudioMemoryFixtureNamed(t, "alpha-project")
	betaDir := copyStudioMemoryFixtureNamed(t, "beta-project")
	if err := os.WriteFile(filepath.Join(betaDir, "beta-note.md"), []byte("---\nname: Beta note\ntype: project\ndescription: Only in beta\n---\nBeta body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nameStudioMemory(t, registryDir, betaDir, 1)
	f, _ := registry.Load(registryDir)
	now := time.Now().UTC()
	if err := control.SaveMemoryDir(f.Entries[1].StateDir, control.MemoryDir{Path: alphaDir, By: "example-person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	m = newStudioMemory(registryDir, nil)
	raw, err := m.MemoryIndex(context.Background())
	if err != nil {
		t.Fatalf("default multi-project index: %v", err)
	}
	var idx studioMemoryIndexDoc
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if idx.Store.Slug != "alpha-project" || idx.Store.Name != "alpha-project" || len(idx.Stores) != 2 ||
		idx.Stores[0].Slug != "alpha-project" || idx.Stores[1].Slug != "beta-project" {
		t.Fatalf("unexpected default index: %+v", idx)
	}
	if _, err := m.MemoryDue(context.Background()); err != nil {
		t.Fatalf("default multi-project due: %v", err)
	}
	betaRaw, handled, err := m.serve(context.Background(), "api/v2/memory/index", map[string][]string{"project": {"beta-project"}})
	if !handled || err != nil {
		t.Fatalf("beta index: handled=%v err=%v", handled, err)
	}
	var betaIdx studioMemoryIndexDoc
	if err := json.Unmarshal(betaRaw, &betaIdx); err != nil {
		t.Fatal(err)
	}
	if betaIdx.Store.Slug != "beta-project" || betaIdx.Store.Records != idx.Store.Records+1 {
		t.Fatalf("beta index mismatch: %+v", betaIdx)
	}
	if strings.Contains(string(betaRaw), betaDir) || strings.Contains(string(betaRaw), alphaDir) {
		t.Fatal("multi-project memory index leaked filesystem path")
	}
	if recRaw, handled, err := m.serve(context.Background(), "api/v2/memory/record/beta-note", map[string][]string{"slug": {"beta-project"}}); !handled || err != nil || !strings.Contains(string(recRaw), "Beta body.") {
		t.Fatalf("beta record via slug param: handled=%v err=%v body=%s", handled, err, recRaw)
	}
	if _, handled, err := m.serve(context.Background(), "api/v2/memory/record/beta-note", map[string][]string{"project": {"alpha-project"}}); !handled || err == nil {
		t.Errorf("alpha project should not serve beta-note: handled=%v err=%v", handled, err)
	}
	for _, bad := range []string{"../secret", ".hidden", "a/b", "missing-project"} {
		if _, handled, err := m.serve(context.Background(), "api/v2/memory/index", map[string][]string{"project": {bad}}); !handled || err == nil || err.Error() != "No such memory store." {
			t.Errorf("bad project %q: handled=%v err=%v", bad, handled, err)
		}
	}
}
