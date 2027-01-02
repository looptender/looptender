//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const indexRecordFiles = "# Fictional records\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"queue-v1","kind":"fact","scope":"example/project","claim":"example queue keeps 10 jobs","status":"superseded","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-source:v1"}}` +
	"\n```\n"

const indexRecordSuccessor = "# Fictional records\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"queue-v2","kind":"fact","scope":"example/project","claim":"example queue keeps 20 jobs","status":"active","observedAt":"2030-01-02T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-source:v2"},"supersedes":["queue-v1"]}` +
	"\n```\n"

func indexFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	private, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, private)
	memDir := filepath.Join(private, "example-project-memory")
	write := func(rel, body string) {
		p := filepath.Join(memDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	note := func(name, desc string) string {
		return "---\nname: " + name + "\ndescription: " + desc + "\nmetadata:\n  type: project\n---\nFictional body.\n"
	}
	write("MEMORY.md", "- [Invoice rounding](invoice-rounding.md) — whole cents\n"+
		"- [Release notes](release-notes.md) — removed\n"+
		"- [Queue size](queue-v1.md) — old queue size\n"+
		"- [Outside](elsewhere.md) — symlink\n"+
		"- [Invoice refunds](invoice-rounding-exceptions.md) — refunds\n")
	write("invoice-rounding.md", note("invoice-rounding", "Example owner 2030-01-02: round invoice totals to whole cents"))
	write("billing-cents.md", note("billing-cents", "Example owner 2030-01-05: round invoice totals to whole cents"))
	write("invoice-rounding-exceptions.md", note("invoice-rounding-exceptions", "Refunds are not rounded to whole cents"))
	write("queue-v1.md", indexRecordFiles)
	write("records/queue-v2.md", indexRecordSuccessor)
	write("outside/target.md", note("outside-target", "A fictional note reached only through a symbolic link"))
	if err := os.Symlink(filepath.Join(memDir, "outside", "target.md"), filepath.Join(memDir, "elsewhere.md")); err != nil {
		t.Fatal(err)
	}
	return f, memDir
}

func runIndex(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"cortex", "index"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func TestCortexIndexCheckReportsWithoutWriting(t *testing.T) {
	_, memDir := indexFixture(t)
	before := dedupeMemoryStamp(t, memDir)
	code, out, errs := runIndex("check", "--memory-dir", memDir)
	if code != exitOK {
		t.Fatalf("check: %d %s", code, errs)
	}
	for _, want := range []string{
		"runtime_authority=none",
		"index lines=5 links=5 links_not_checked=1 notes=4 findings=4 missing_target=1 duplicate_index_line=0 superseded_still_indexed=1 unindexed_note=1 same_name=0 same_text=1 index_over_limit=0 left_out_but_indexed=0 left_out_rule=0 left_out_unreadable=0 index_note_not_linked=0 skipped_pinned=0 skipped_superseded=0 skipped_files=0 truncated=false records_unread=false",
		"proposals not written; add --propose to write them",
		"finding 1 missing_target action=fix_link_or_remove_index_line proposal=.proposals/index-",
		"superseded_still_indexed action=repoint_index_line",
		"unindexed_note action=add_index_line",
		"same_text action=merge_by_supersession",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "rounding") || strings.Contains(out, "queue") {
		t.Fatalf("default output names notes:\n%s", out)
	}
	if strings.Contains(out, "invoice-rounding-exceptions") {
		t.Fatalf("lookalike note grouped:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(memDir, ".proposals")); !os.IsNotExist(err) {
		t.Fatalf("check without --propose wrote proposals: %v", err)
	}
	if after := dedupeMemoryStamp(t, memDir); after != before {
		t.Fatal("memory files changed")
	}

	code, out, _ = runIndex("check", "--memory-dir", memDir, "--private")
	for _, want := range []string{
		"  target: release-notes.md",
		"  index line 2: - [Release notes](release-notes.md) — removed",
		"  notes: queue-v1.md, records/queue-v2.md",
		"  suggested survivor: records/queue-v2.md (the superseding note is not indexed; point this line at it)",
		"  evidence: every record in queue-v1.md is superseded (queue-v1) by records in records/queue-v2.md",
		"  proposed line: - [Billing cents](billing-cents.md) — Example owner 2030-01-05: round invoice totals to whole cents",
		"  notes: billing-cents.md, invoice-rounding.md",
		"  suggested survivor: billing-cents.md (newer)",
	} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Fatalf("private output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "invoice-rounding-exceptions.md, ") || strings.Contains(out, ", invoice-rounding-exceptions.md") {
		t.Fatalf("lookalike note grouped:\n%s", out)
	}
}

func TestCortexIndexProposeWritesProposalsOnly(t *testing.T) {
	f, memDir := indexFixture(t)
	before := dedupeMemoryStamp(t, memDir)
	code, out, errs := runIndex("check", "--memory-dir", memDir, "--propose")
	if code != exitOK || !strings.Contains(out, "proposals written=4 already_proposed=0 capped=0 dir=.proposals") {
		t.Fatalf("propose: %d %s %s", code, out, errs)
	}
	if after := dedupeMemoryStamp(t, memDir); after != before {
		t.Fatal("memory files changed")
	}
	entries, err := os.ReadDir(filepath.Join(memDir, ".proposals"))
	if err != nil || len(entries) != 4 {
		t.Fatalf("proposals = %v %v", entries, err)
	}
	kinds := map[string]bool{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(memDir, ".proposals", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var p struct {
			V                int
			Type             string
			RuntimeAuthority string
			File             string
			Finding          string
			Paths            []string
		}
		if err := json.Unmarshal(b, &p); err != nil || p.V != 1 || p.Type != "index_proposal" || p.RuntimeAuthority != "none" || p.File != e.Name() {
			t.Fatalf("proposal %s = %s", e.Name(), b)
		}
		kinds[p.Finding] = true
	}
	if len(kinds) != 4 {
		t.Fatalf("finding kinds = %v", kinds)
	}

	code, out, _ = runIndex("check", "--memory-dir", memDir, "--propose")
	if code != exitOK || !strings.Contains(out, "proposals written=0 already_proposed=4") {
		t.Fatalf("rerun: %d\n%s", code, out)
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	code, out, _ = f.run("cortex", "recall", "--query", "index_proposal suggestedSurvivor")
	if code != exitOK || strings.Contains(out, ".proposals") || !strings.Contains(out, `"matchedFiles":0`) {
		t.Fatalf("recall found a proposal: %d %s", code, out)
	}
	code, out, _ = f.run("cortex", "index", "check", "--json")
	var report struct {
		Notes    int
		Findings []struct {
			Finding string
			Paths   []string
			File    string
		}
	}
	if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || report.Notes != 4 || len(report.Findings) != 4 || report.Findings[0].Paths != nil || report.Findings[0].File == "" {
		t.Fatalf("json via loop: %d %s", code, out)
	}
}

func TestCortexIndexRefusesBadArgumentsAndMissingIndex(t *testing.T) {
	f, memDir := indexFixture(t)
	if code, _, _ := f.run("cortex", "index", "check", "--memory-dir", memDir); code == exitOK {
		t.Fatal("-c with --memory-dir accepted")
	}
	for _, args := range [][]string{
		{},
		{"fix"},
		{"check", "--memory-dir", "relative/memory"},
		{"check", "--memory-dir", memDir, "extra"},
	} {
		if code, _, _ := runIndex(args...); code == exitOK {
			t.Fatalf("%v accepted", args)
		}
	}
	if err := os.Remove(filepath.Join(memDir, "MEMORY.md")); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runIndex("check", "--memory-dir", memDir, "--propose"); code != 1 || !strings.Contains(errs, "index_unavailable") {
		t.Fatalf("missing index: %d %s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(memDir, ".proposals")); !os.IsNotExist(err) {
		t.Fatalf("refused runs wrote proposals: %v", err)
	}
}
