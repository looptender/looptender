//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const dedupeRecordFile = "# Fictional records\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"cache-v1","kind":"fact","scope":"example/project","claim":"example builds share one cache directory across lanes","status":"superseded","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-source:v1"}}` +
	"\n```\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"cache-v2","kind":"fact","scope":"example/project","claim":"example builds share one cache directory across all lanes","status":"active","observedAt":"2030-01-02T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-source:v2"},"supersedes":["cache-v1"]}` +
	"\n```\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"release-wait-a","kind":"control_note","scope":"example/project","claim":"example release waits for the docs page","status":"active","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-source:a"}}` +
	"\n```\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"release-wait-b","kind":"control_note","scope":"example/project","claim":"example release waits for the docs page","status":"active","observedAt":"2030-01-02T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-source:b"}}` +
	"\n```\n"

func dedupeFixture(t *testing.T) (*fixture, string) {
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
	noteBody := func(name, typ, desc string) string {
		return "---\nname: " + name + "\ndescription: " + desc + "\nmetadata:\n  type: " + typ + "\n---\nFictional body.\n"
	}
	write("MEMORY.md", "- [Invoice rounding](invoice-rounding.md) — fictional index\n")
	write("invoice-rounding.md", noteBody("invoice-rounding", "feedback", "example owner 2030-01-02: round invoice totals to whole cents in the billing export"))
	write("billing-rounding.md", noteBody("billing-rounding", "feedback", "example owner 2030-01-05: round invoice totals to whole cents in billing export"))
	write("cache-use.md", noteBody("cache-use", "project", "use the shared cache for example builds in every lane"))
	write("cache-avoid.md", noteBody("cache-avoid", "project", "do not use the shared cache for example builds in every lane"))
	write("deploy-approval-a.md", noteBody("deploy-approval-a", "project", "example owner approved the staging deploy"))
	write("deploy-approval-b.md", noteBody("deploy-approval-b", "project", "example owner approved the staging deploy"))
	write("records/example-records.md", dedupeRecordFile)
	return f, memDir
}

func runDedupe(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"cortex", "dedupe"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func dedupeMemoryStamp(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && info.Name() == ".proposals" {
			return filepath.SkipDir
		}
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			lines = append(lines, p+" "+info.ModTime().String()+" "+string(b))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func TestCortexDedupeProposesOnlyTheTrueDuplicate(t *testing.T) {
	f, memDir := dedupeFixture(t)
	before := dedupeMemoryStamp(t, memDir)
	code, out, errs := runDedupe("propose", "--memory-dir", memDir)
	if code != exitOK {
		t.Fatalf("propose: %d %s", code, errs)
	}
	for _, want := range []string{
		"runtime_authority=none",
		"dedupe items=10 pairs=1 written=1 already_proposed=0 capped=0 threshold=0.50 skipped_pinned=4 skipped_superseded=1 skipped_same_chain=0 skipped_near_miss=1 skipped_scope=0",
		"skipped_files=0 files_not_compared=1 truncated=false",
		"kind note:feedback items=2 pairs=1",
		"kind record:control_note items=2 pairs=0",
		"top 1 score=",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "rounding") {
		t.Fatalf("default output names records:\n%s", out)
	}
	if after := dedupeMemoryStamp(t, memDir); after != before {
		t.Fatal("memory files changed")
	}
	entries, err := os.ReadDir(filepath.Join(memDir, ".proposals"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("proposals = %v %v", entries, err)
	}
	b, err := os.ReadFile(filepath.Join(memDir, ".proposals", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		First, Second     struct{ ID string }
		Score             float64
		SuggestedSurvivor string
		Suggested         struct{ Supersedes []string } `json:"suggestedSupersedes"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.First.ID != "billing-rounding.md" || p.Second.ID != "invoice-rounding.md" || p.SuggestedSurvivor != "billing-rounding.md" || len(p.Suggested.Supersedes) != 1 || p.Score < 0.6 {
		t.Fatalf("proposal = %s", b)
	}

	code, out, _ = runDedupe("propose", "--memory-dir", memDir, "--private")
	if code != exitOK || !strings.Contains(out, "written=0 already_proposed=1") || !strings.Contains(out, "first=billing-rounding.md second=invoice-rounding.md survivor=billing-rounding.md") {
		t.Fatalf("rerun: %d\n%s", code, out)
	}
	code, out, _ = f.run("cortex", "recall", "--query", "dedupe_proposal")
	if code != 1 || !strings.Contains(out, "memory_dir_not_named") {
		t.Fatalf("recall without memory dir: %d %s", code, out)
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	code, out, _ = f.run("cortex", "recall", "--query", "dedupe_proposal suggestedSurvivor")
	if code != exitOK || strings.Contains(out, ".proposals") || !strings.Contains(out, `"matchedFiles":0`) {
		t.Fatalf("recall found a proposal: %d %s", code, out)
	}
	code, out, _ = f.run("cortex", "dedupe", "propose", "--json")
	var report struct {
		Items, Pairs, AlreadyProposed int
		Top                           []struct{ First struct{ ID string } }
	}
	if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || report.Items != 10 || report.Pairs != 1 || report.AlreadyProposed != 1 || len(report.Top) != 1 || report.Top[0].First.ID != "" {
		t.Fatalf("json via loop: %d %s", code, out)
	}
}

func TestCortexDedupeRefusesBadArguments(t *testing.T) {
	f, memDir := dedupeFixture(t)
	if code, _, _ := f.run("cortex", "dedupe", "propose", "--memory-dir", memDir); code == exitOK {
		t.Fatal("-c with --memory-dir accepted")
	}
	for _, args := range [][]string{
		{},
		{"merge"},
		{"propose", "--memory-dir", memDir, "--threshold", "0"},
		{"propose", "--memory-dir", memDir, "--threshold", "1.5"},
		{"propose", "--memory-dir", memDir, "--top", "101"},
		{"propose", "--memory-dir", "relative/memory"},
		{"propose", "--memory-dir", memDir, "extra"},
	} {
		if code, _, _ := runDedupe(args...); code == exitOK {
			t.Fatalf("%v accepted", args)
		}
	}
	if _, err := os.Stat(filepath.Join(memDir, ".proposals")); !os.IsNotExist(err) {
		t.Fatalf("refused runs wrote proposals: %v", err)
	}
}
