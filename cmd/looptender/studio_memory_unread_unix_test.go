//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender-studio/test/contract"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

type unreadNotice struct {
	Code           string `json:"code"`
	Project        string `json:"project"`
	Files          int    `json:"files"`
	RefusedFiles   int    `json:"refusedFiles"`
	File           string `json:"file"`
	RecordsLeftOut bool   `json:"recordsLeftOut"`
	Text           string `json:"text"`
}

func unreadDecision(version int, id, status, claim, relations string) string {
	return "```cortex-record\n" + fmt.Sprintf(
		`{"schemaVersion":%d,"id":%q,"kind":"person_decision","scope":"example/invoices","claim":%q,"status":%q,"observedAt":"2030-01-04T00:00:00Z","provenance":{"kind":"recorded_person_statement","sourceRef":"example-chat","verbatimStatement":"fictional words"}%s}`,
		version, id, claim, status, relations) + "\n```\n"
}

func unreadStore(t *testing.T, files map[string]string) (*studioMemory, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "example-invoices", "memory")
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := newStudioMemory("", func() time.Time { return time.Date(2030, 1, 10, 0, 0, 0, 0, time.UTC) })
	m.projects = []studioMemoryProject{{slug: "example-invoices", name: "example-invoices", dir: dir}}
	m.at = time.Now().Add(time.Hour)
	return m, dir
}

func unreadGet(t *testing.T, m *studioMemory, rest, def string, into any) []unreadNotice {
	t.Helper()
	tail, q, _ := strings.Cut(rest, "?")
	query, err := url.ParseQuery(q)
	if err != nil {
		t.Fatal(err)
	}
	body, handled, err := m.serve(context.Background(), studioMemoryPrefix+tail, query)
	if err != nil || !handled {
		t.Fatalf("%s: %v %v", rest, handled, err)
	}
	schema, err := contract.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(def, body); err != nil {
		t.Errorf("%s does not match %s: %v", rest, def, err)
	}
	var extra struct {
		Unread []unreadNotice `json:"unread"`
	}
	if err := json.Unmarshal(body, &extra); err != nil {
		t.Fatal(err)
	}
	if into != nil {
		if err := json.Unmarshal(body, into); err != nil {
			t.Fatal(err)
		}
	}
	return extra.Unread
}

func unreadProject() map[string]string {
	return map[string]string{
		"MEMORY.md":   "- [Rounding](rounding.md)\n",
		"rounding.md": "# Rounding\n\nThe release rounds invoices to cents.\n",
		"releases.md": unreadDecision(1, "release-window", "active", "Ship the example release on Tuesdays", ""),
		"totals.md":   unreadDecision(1, "invoice-totals", "active", "Show release totals without tax", ""),
	}
}

func TestStudioMemorySaysWhenOneRecordHidesTheRest(t *testing.T) {
	files := unreadProject()
	files["later.md"] = unreadDecision(9, "release-window-new", "active", "Ship the example release on Thursdays", `,"supersedes":["release-window"]`)
	m, dir := unreadStore(t, files)

	var idx studio.MemoryIndex
	var recall studio.MemoryRecall
	var decisions studio.MemoryDecisions
	for rest, notices := range map[string][]unreadNotice{
		"index":     unreadGet(t, m, "index", "memoryIndex", &idx),
		"recall":    unreadGet(t, m, "recall?q=release", "memoryRecall", &recall),
		"decisions": unreadGet(t, m, "decisions", "memoryDecisions", &decisions),
	} {
		if len(notices) != 1 {
			t.Errorf("%s: want one notice, got %+v", rest, notices)
			continue
		}
		n := notices[0]
		if n.Code != "unsupported_schema" || n.Project != "example-invoices" || n.Files != 3 || n.RefusedFiles != 1 || n.File != "later.md" || !n.RecordsLeftOut {
			t.Errorf("%s: %+v", rest, n)
		}
		for _, want := range []string{"example-invoices", "1 of its 3 record files", `"later.md"`, "unsupported_schema", "record version this build does not read", "Decisions, due items, search and the record count"} {
			if !strings.Contains(n.Text, want) {
				t.Errorf("%s text lacks %q: %s", rest, want, n.Text)
			}
		}
		if strings.Contains(n.Text, dir) {
			t.Errorf("%s text carries the store's path: %s", rest, n.Text)
		}
	}
	if len(decisions.Items) != 0 {
		t.Errorf("a decision with an unread successor is shown as current: %+v", decisions.Items)
	}
	if idx.Store.Records != 1 {
		t.Errorf("count: %+v", idx.Store)
	}
	if len(recall.Results) != 1 || recall.Results[0].File != "rounding.md" {
		t.Errorf("recall: %+v", recall.Results)
	}
	if _, err := m.MemoryDue(context.Background()); err == nil || !strings.Contains(err.Error(), "unsupported_schema") {
		t.Errorf("due: %v", err)
	}
	if _, err := m.MemoryRecord(context.Background(), "release-window"); err == nil || !strings.Contains(err.Error(), "unsupported_schema") {
		t.Errorf("a record that was left out: %v", err)
	}
	if _, err := m.MemoryRecord(context.Background(), "rounding"); err != nil {
		t.Errorf("a plain note: %v", err)
	}
}

func TestStudioMemoryIsSilentWhenEverythingWasRead(t *testing.T) {
	m, _ := unreadStore(t, unreadProject())
	var decisions studio.MemoryDecisions
	for rest, def := range map[string]string{"index": "memoryIndex", "recall?q=release": "memoryRecall"} {
		if n := unreadGet(t, m, rest, def, nil); len(n) != 0 {
			t.Errorf("%s: %+v", rest, n)
		}
	}
	if n := unreadGet(t, m, "decisions", "memoryDecisions", &decisions); len(n) != 0 || len(decisions.Items) != 2 {
		t.Errorf("decisions: %+v %+v", decisions, n)
	}
	if _, err := m.MemoryRecord(context.Background(), "missing"); err == nil || err.Error() != "No such record." {
		t.Errorf("missing record: %v", err)
	}
}

func TestStudioMemoryNeverShowsASupersededDecisionFromAPartialRead(t *testing.T) {
	old := unreadDecision(1, "release-window", "active", "Ship the example release on Tuesdays", "")
	successor := unreadDecision(1, "release-window-new", "active", "Ship the example release on Thursdays", `,"supersedes":["release-window"]`)

	t.Run("more record files than are read together", func(t *testing.T) {
		files := map[string]string{"a.md": old, "z.md": successor}
		for i := 0; i < cortexrecords.MaxFiles; i++ {
			files[fmt.Sprintf("m%02d.md", i)] = unreadDecision(1, fmt.Sprintf("example-%02d", i), "active", "A fictional choice", "")
		}
		m, _ := unreadStore(t, files)
		var d studio.MemoryDecisions
		n := unreadGet(t, m, "decisions", "memoryDecisions", &d)
		if len(d.Items) != 0 || len(n) != 1 || n[0].Code != "input_bound_exceeded" || n[0].Files != cortexrecords.MaxFiles+2 || n[0].RefusedFiles != 0 {
			t.Fatalf("%+v %+v", d.Items, n)
		}
	})
	t.Run("a file that cannot be read", func(t *testing.T) {
		m, _ := unreadStore(t, map[string]string{"a.md": old, "z.md": successor + strings.Repeat("x", cortexrecords.MaxFileBytes)})
		var d studio.MemoryDecisions
		n := unreadGet(t, m, "decisions", "memoryDecisions", &d)
		if len(d.Items) != 0 || len(n) != 1 || n[0].Code != "memory_scan_incomplete" || n[0].Files != 1 || !n[0].RecordsLeftOut {
			t.Fatalf("%+v %+v", d.Items, n)
		}
		if _, err := m.MemoryDue(context.Background()); err == nil || !strings.Contains(err.Error(), "memory_scan_incomplete") {
			t.Fatalf("due: %v", err)
		}
	})
	t.Run("a record file too large to search", func(t *testing.T) {
		m, _ := unreadStore(t, map[string]string{"a.md": old, "z.md": successor + strings.Repeat("x", cortexrecall.MaxFileBytes)})
		var d studio.MemoryDecisions
		if n := unreadGet(t, m, "decisions", "memoryDecisions", &d); len(n) != 0 || len(d.Items) != 1 || d.Items[0].ID != "release-window-new" {
			t.Fatalf("%+v %+v", d.Items, n)
		}
		if n := unreadGet(t, m, "recall?q=release", "memoryRecall", nil); len(n) != 1 || n[0].Code != "byte_limit" || n[0].Files != 1 || n[0].RecordsLeftOut {
			t.Fatalf("recall: %+v", n)
		}
		var idx studio.MemoryIndex
		if n := unreadGet(t, m, "index", "memoryIndex", &idx); len(n) != 0 || idx.Store.Records != 2 {
			t.Fatalf("index: %+v %+v", idx.Store, n)
		}
	})
}

func TestStudioMemoryKeepsRecordsBesideALargePlainNote(t *testing.T) {
	files := unreadProject()
	files["log.md"] = strings.Repeat("A fictional release log line.\n", cortexrecall.MaxFileBytes/20)
	m, _ := unreadStore(t, files)
	var d studio.MemoryDecisions
	if n := unreadGet(t, m, "decisions", "memoryDecisions", &d); len(n) != 0 || len(d.Items) != 2 {
		t.Fatalf("decisions: %+v %+v", d.Items, n)
	}
	for rest, def := range map[string]string{"index": "memoryIndex", "recall?q=release": "memoryRecall"} {
		if n := unreadGet(t, m, rest, def, nil); len(n) != 1 || n[0].Code != "byte_limit" || n[0].Files != 1 || n[0].RecordsLeftOut {
			t.Errorf("%s: %+v", rest, n)
		}
	}
}

type unreadPageBackend struct{ *studioMemory }

func (unreadPageBackend) Info(context.Context, string) (json.RawMessage, error) {
	return json.RawMessage(`{"schemaVersion":2}`), nil
}

func (unreadPageBackend) Snapshot(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"schemaVersion":2}`), nil
}

func (unreadPageBackend) Subscribe(context.Context) (<-chan json.RawMessage, error) {
	return nil, errStudioStreamsFull
}

func (unreadPageBackend) Prepare(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func (unreadPageBackend) Confirm(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func unreadPage(t *testing.T, m *studioMemory, path string) string {
	t.Helper()
	return unreadPageFrom(t, studio.New(unreadPageBackend{m}), path)
}

func unreadPageFrom(t *testing.T, pages http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, rec.Code, body)
	}
	return html.UnescapeString(body)
}

func unreadPageHas(t *testing.T, body string, want map[string]int) {
	t.Helper()
	for text, times := range want {
		if got := strings.Count(body, text); got != times {
			t.Errorf("the page shows %q %d times, want %d", text, got, times)
		}
	}
}

func TestPinnedStudioMemoryPageShowsWhyRecordsAreMissing(t *testing.T) {
	files := unreadProject()
	files["later.md"] = unreadDecision(9, "release-window-new", "active", "Ship the example release on Thursdays", "")
	m, _ := unreadStore(t, files)
	notices := unreadGet(t, m, "index", "memoryIndex", nil)
	if len(notices) != 1 {
		t.Fatalf("notices: %+v", notices)
	}
	unreadPageHas(t, unreadPage(t, m, "/memory?q=tuesdays"), map[string]int{
		"Records in example-invoices are not shown: they could not all be read.": 1,
		notices[0].Text:                                      1,
		"1 note · records not shown":                         1,
		"read due items.":                                    1,
		"Decisions are not shown;":                           1,
		"No decisions recorded.":                             0,
		"Nothing found in notes; records were not searched.": 1,
		"Ship the example release":                           0,
	})
}

func TestPinnedStudioMemoryPageSaysWhichFilesWereNotSearched(t *testing.T) {
	files := unreadProject()
	files["log.md"] = strings.Repeat("A fictional release log line.\n", cortexrecall.MaxFileBytes/20)
	m, _ := unreadStore(t, files)
	unreadPageHas(t, unreadPage(t, m, "/memory?q=tuesdays"), map[string]int{
		"1 memory file in example-invoices is past the search size limit and is not searched.":          1,
		"1 memory file in example-invoices is past the search size limit and is not counted or listed.": 1,
		"are not shown": 0,
		"3 records":     1,
	})
}

func TestPinnedStudioMemoryPageIsSilentWhenEverythingWasRead(t *testing.T) {
	m, _ := unreadStore(t, unreadProject())
	unreadPageHas(t, unreadPage(t, m, "/memory?q=tuesdays"), map[string]int{
		"data-memory-unread": 0, "not shown": 0, "not searched": 0, "3 records": 1,
		`<span class="decision-title">Ship the example release on Tuesdays</span>`: 1,
	})
}

func TestPinnedStudioMemoryPageKeepsFailedReadsApartFromEmptyOnes(t *testing.T) {
	const decision = `<span class="decision-title">Ship the example release on Tuesdays</span>`
	m, dir := unreadStore(t, unreadProject())
	before := studio.New(unreadPageBackend{m})
	unreadPageHas(t, unreadPageFrom(t, before, "/memory"), map[string]int{decision: 1, "Can't read decisions.": 0, "Not current": 0})

	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	m.stores = map[string]*studioMemoryStore{}
	reason := errStudioMemoryUnread.Error()
	if _, err := m.MemoryDecisions(context.Background()); err == nil || err.Error() != reason {
		t.Fatalf("a store that is gone: %v", err)
	}
	never := map[string]int{"No decisions recorded.": 0, "The index is empty.": 0, "Nothing is due.": 0, "0 results": 0}
	unreadPageHas(t, unreadPage(t, m, "/memory?q=release"), never)
	unreadPageHas(t, unreadPage(t, m, "/memory?q=release"), map[string]int{
		"Can't read memory.": 1, "Can't read decisions.": 1, "Can't read due items.": 1, "Search failed.": 1,
		reason: 1, decision: 0, "Not current": 0,
	})
	kept := unreadPageFrom(t, before, "/memory")
	unreadPageHas(t, kept, map[string]int{"No decisions recorded.": 0, "The index is empty.": 0, "Can't read decisions. Not current; last read": 1, decision: 1, reason: 1})

	if err := os.Rename(dir+"-moved", dir); err != nil {
		t.Fatal(err)
	}
	unreadPageHas(t, unreadPageFrom(t, before, "/memory"), map[string]int{decision: 1, "Can't read decisions.": 0, "Not current": 0})
	unreadPageHas(t, unreadPageFrom(t, before, "/memory?record=missing"), map[string]int{"No record missing.": 1, "Can't read missing.": 0})
}

func TestPinnedStudioDueBadgeTellsNoStoreFromAFailedRead(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	registryDir := dockScratch(t, t.TempDir(), dockNow)
	m := newStudioMemory(registryDir, nil)
	const hidden = `data-badge="due" hidden>`
	const failed = `data-badge="due" title="Due items could not be read."><span data-badge-count>?</span>`
	check := func(name string, reason error, want map[string]int) {
		t.Helper()
		m.at = time.Time{}
		if _, err := m.MemoryDue(context.Background()); err != reason {
			t.Fatalf("%s: due answers %v, want %v", name, err, reason)
		}
		unreadPageHas(t, unreadPage(t, m, "/"), want)
	}
	if errStudioMemoryNone.Error() != "No memory store is named." {
		t.Errorf("Studio compares with another text than %q", errStudioMemoryNone)
	}
	check("no store named", errStudioMemoryNone, map[string]int{hidden: 1, failed: 0})
	dir := copyStudioMemoryFixtureNamed(t, "example-project")
	nameStudioMemory(t, registryDir, dir, 1)
	check("a store named", nil, map[string]int{failed: 0})
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	check("the named store is gone", errStudioMemoryUnread, map[string]int{hidden: 0, failed: 1})
}
