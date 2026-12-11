//go:build unix

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/cortexrecall"
)

const studioSharedRulesFixture = `# Shared rules — example projects

Rules the owner keeps for every example project. Read at takeover.

Revision: 3 — 2030-01-05 (revision 3 adds rule 3)

## Rules

1. **Models.** Coordinators run the model the owner chose. Switch in place, never by a new thread.

2. **One lane per task.** One lane per pull request.
Lanes report when blocked.

3. **Retired coordinators are archived.**
   - Copy records into memory first.
   - Then archive the thread.

4. **Receipts.** Record a receipt in ROOT/projects/example-alpha/memory/receipts.md, not elsewhere.

## What this is not

Not a permission.
`

const studioSharedReceiptsFixture = `# Shared rules record

Read receipts (revision, coordinator, date):

- 2 — Example Alpha thr_exampleaa — 2030-01-02: read in full.
- 3 — Example Alpha thr_examplebb — 2030-01-05: author of revision 3.
- 2 — Example Beta thr_examplecc — 2030-01-03: read in full.
- rule 3 (header still says 2) — Example Beta thr_examplecc — 2030-01-06: read rule 3.
`

func studioSharedTestRoot(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	cortex := filepath.Join(root, "cortex")
	if err := os.MkdirAll(filepath.Join(cortex, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_CORTEX_ROOT", filepath.Join(cortex, "projects"))
	return root, cortex
}

func TestStudioSharedRulesParseTitlesSummariesAndText(t *testing.T) {
	_, cortex := studioSharedTestRoot(t)
	paths, ok := studioSharedRulesPaths()
	if !ok || paths.file != filepath.Join(cortex, "shared", "memory", "RULES.md") {
		t.Fatalf("paths = %+v, %v", paths, ok)
	}
	src := strings.ReplaceAll(studioSharedRulesFixture, "ROOT/", cortex+"/")
	doc := parseStudioSharedRules([]byte(src), paths)
	if doc.Title != "Shared rules — example projects" || doc.Revision != "3" || doc.RevisedOn != "2030-01-05" {
		t.Fatalf("head = %q %q %q", doc.Title, doc.Revision, doc.RevisedOn)
	}
	if doc.Intro != "Rules the owner keeps for every example project. Read at takeover." {
		t.Errorf("intro = %q", doc.Intro)
	}
	if len(doc.Rules) != 4 {
		t.Fatalf("rules = %+v", doc.Rules)
	}
	want := []studio.SharedRule{
		{Number: 1, Title: "Models", Summary: "Coordinators run the model the owner chose.", Text: "Coordinators run the model the owner chose. Switch in place, never by a new thread."},
		{Number: 2, Title: "One lane per task", Summary: "One lane per pull request.", Text: "One lane per pull request.\nLanes report when blocked."},
		{Number: 3, Title: "Retired coordinators are archived", Summary: "Copy records into memory first.", Text: "- Copy records into memory first.\n   - Then archive the thread."},
		{Number: 4, Title: "Receipts", Summary: "Record a receipt in projects/example-alpha/memory/receipts.md, not elsewhere.", Text: "Record a receipt in projects/example-alpha/memory/receipts.md, not elsewhere."},
	}
	for i, w := range want {
		if doc.Rules[i] != w {
			t.Errorf("rule %d = %+v, want %+v", i+1, doc.Rules[i], w)
		}
	}
	for _, r := range doc.Rules {
		if strings.Contains(r.Text, cortex) || strings.Contains(r.Text, "Not a permission") {
			t.Errorf("rule %d carries a host path or a later section: %q", r.Number, r.Text)
		}
	}
}

func TestStudioSharedRulesShortenPathsInTitles(t *testing.T) {
	root, cortex := studioSharedTestRoot(t)
	home := filepath.Join(root, "home-example")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	paths, ok := studioSharedRulesPaths()
	if !ok {
		t.Fatal("no shared rules paths")
	}
	src := "# Shared rules from " + home + "/notes/rules.md\n\nRevision 1 — 2030-01-01\n\n1. **Read " + cortex + "/projects/example-alpha/memory/receipts.md and " + home + "/notes/list.md.** Then act.\n"
	doc := parseStudioSharedRules([]byte(src), paths)
	if doc.Title != "Shared rules from ~/notes/rules.md" {
		t.Errorf("title = %q", doc.Title)
	}
	if len(doc.Rules) != 1 || doc.Rules[0].Title != "Read projects/example-alpha/memory/receipts.md and ~/notes/list.md" {
		t.Fatalf("rules = %+v", doc.Rules)
	}
	for _, text := range []string{doc.Title, doc.Rules[0].Title} {
		if strings.Contains(text, root) {
			t.Errorf("a title carries a host path: %q", text)
		}
	}
}

func TestStudioSharedReceiptsKeepEachProjectsLatest(t *testing.T) {
	got := parseStudioSharedReceipts([]byte(studioSharedReceiptsFixture))
	want := []studio.SharedReceipt{{Project: "Example Alpha", Revision: "3", ReadOn: "2030-01-05"}, {Project: "Example Beta", Revision: "2", ReadOn: "2030-01-03"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("receipts = %+v", got)
	}
}

func TestStudioMemorySharedReadsTheFileBesideProjects(t *testing.T) {
	_, cortex := studioSharedTestRoot(t)
	m := newStudioMemory(t.TempDir(), func() time.Time { return time.Date(2030, 1, 6, 0, 0, 0, 0, time.UTC) })
	if _, err := m.MemoryShared(context.Background()); err != errStudioMemoryNoShared {
		t.Fatalf("no file: %v", err)
	}
	dir := filepath.Join(cortex, "shared", "memory")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "RULES.md"), []byte(studioSharedRulesFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := m.MemoryShared(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var doc studio.MemoryShared
	if err := json.Unmarshal(raw, &doc); err != nil || doc.File != "RULES.md" || len(doc.Rules) != 4 || doc.Receipts != nil || doc.ModifiedAt.IsZero() || doc.SchemaVersion != studioSchemaVersion {
		t.Fatalf("doc = %+v, %v", doc, err)
	}
	if strings.Contains(string(raw), cortex) {
		t.Fatalf("the document carries a host path: %s", raw)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.md")
	os.WriteFile(target, []byte(studioSharedRulesFixture), 0o600)
	os.Remove(filepath.Join(dir, "RULES.md"))
	if err := os.Symlink(target, filepath.Join(dir, "RULES.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.MemoryShared(context.Background()); err != errStudioMemoryShareRead {
		t.Fatalf("a symbolic link was followed: %v", err)
	}
	os.Remove(filepath.Join(dir, "RULES.md"))
	if err := os.WriteFile(filepath.Join(dir, "RULES.md"), []byte(strings.Repeat("x", studioSharedMaxBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.MemoryShared(context.Background()); err != errStudioMemoryShareRead {
		t.Fatalf("an over-size file: %v", err)
	}
}

func TestStudioSharedRulesWriteHomePathsWithATildeAndClipFields(t *testing.T) {
	root, cortex := studioSharedTestRoot(t)
	home := filepath.Join(root, "home")
	paths, ok := studioSharedRulesPaths()
	if !ok {
		t.Fatal("no paths")
	}
	long := strings.Repeat("é", 300)
	src := "# " + long + "\n\nSee " + home + "/private/intro.md.\n\nRevision: " + strings.Repeat("1.", 30) + "1 — 2030-01-05\n\n" +
		"1. **" + long + ".** Notes at " + home + "/private/notes.md and " + cortex + "/projects/example-alpha/memory/a.md and /srv/example/rules.md.\n"
	doc := parseStudioSharedRules([]byte(src), paths)
	if len(doc.Rules) != 1 {
		t.Fatalf("rules = %+v", doc.Rules)
	}
	if want := "Notes at ~/private/notes.md and projects/example-alpha/memory/a.md and /srv/example/rules.md."; doc.Rules[0].Text != want {
		t.Errorf("text = %q", doc.Rules[0].Text)
	}
	if doc.Intro != "See ~/private/intro.md." {
		t.Errorf("intro = %q", doc.Intro)
	}
	if len(doc.Title) > studioSharedMaxTitle || len(doc.Rules[0].Title) > studioSharedMaxTitle || len(doc.Revision) > studioSharedMaxRevision || doc.Title == "" || doc.Revision == "" {
		t.Errorf("unclipped: title %d, rule title %d, revision %d", len(doc.Title), len(doc.Rules[0].Title), len(doc.Revision))
	}
	for _, f := range []string{doc.Title, doc.Rules[0].Title, doc.Revision} {
		if !utf8.ValidString(f) {
			t.Errorf("cut inside a character: %q", f)
		}
	}
}

func TestStudioMemoryMarksLinksToTheSharedRules(t *testing.T) {
	_, cortex := studioSharedTestRoot(t)
	abs := filepath.Join(cortex, "shared", "memory", "RULES.md")
	files := []cortexrecall.File{
		{Path: "MEMORY.md", Content: []byte("- [Shared rules](" + abs + ") — read in full at takeover\n- [Takeover](takeover.md) — reads " + abs + "\n")},
		{Path: "takeover.md", Content: []byte("---\nname: Takeover\n---\n\nRead [the rules](" + abs + ") first, then " + abs + " again.\n")},
		{Path: "plain.md", Content: []byte("# Plain\n\nNothing shared here.\n")},
	}
	s := buildStudioMemoryStore(filepath.Join(cortex, "projects", "example-alpha", "memory"), files, time.Date(2030, 1, 6, 0, 0, 0, 0, time.UTC))
	idx := s.index(nil)
	if idx.SharedRules == nil || idx.SharedRules.Title != "Shared rules" || idx.SharedRules.Line != "read in full at takeover" {
		t.Fatalf("index shared link = %+v", idx.SharedRules)
	}
	if len(idx.Entries) != 1 || idx.Entries[0].ID != "takeover" {
		t.Fatalf("entries = %+v", idx.Entries)
	}
	r, err := s.record("takeover")
	if err != nil || !r.SharedRules || r.Claim != "Read the rules (shared/memory/RULES.md) first, then shared/memory/RULES.md again." {
		t.Fatalf("record = %+v, %v", r, err)
	}
	if r, _ := s.record("plain"); r.SharedRules {
		t.Fatal("a record that does not name the file is marked")
	}
}
