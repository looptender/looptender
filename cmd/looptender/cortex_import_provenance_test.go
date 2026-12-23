//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexrecords"
)

const importedMemoryRecords = "```cortex-record\n" +
	`{"schemaVersion":3,"id":"changelog-voice","kind":"fact","scope":"example/invoices","claim":"Changelog entries describe what changed for a user","status":"active","observedAt":"2030-01-04T00:00:00Z","provenance":{"kind":"import","sourceRef":"import:bb:3f9c2a1b@2030-01-04"}}` +
	"\n```\n\n```cortex-record\n" +
	`{"schemaVersion":3,"id":"release-window","kind":"person_decision","scope":"example/invoices","claim":"Ship the example release on Thursdays only","status":"active","observedAt":"2030-01-04T00:00:00Z","provenance":{"kind":"import","sourceRef":"import:bb:3f9c2a1b@2030-01-04","verbatimStatement":"releases go out on thursdays"}}` +
	"\n```\n\n```cortex-record\n" +
	`{"schemaVersion":3,"id":"rerun-export","kind":"lane_obligation","scope":"example/invoices","claim":"Rerun the export check before the next release","status":"active","observedAt":"2030-01-04T00:00:00Z","provenance":{"kind":"import","sourceRef":"import:bb:3f9c2a1b@2030-01-04"},"fireOn":{"wake":true}}` +
	"\n```\n"

func TestCortexCommandsReadTheImportProvenanceKind(t *testing.T) {
	f, records, _ := obligationsSetup(t)
	imported := filepath.Join(filepath.Dir(records), "imported.md")
	if err := os.WriteFile(imported, []byte(importedMemoryRecords), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := recordsRun("--file", imported, "--json"); code != exitOK || !strings.Contains(strings.ReplaceAll(out, " ", ""), `"import":3`) {
		t.Errorf("records: %d %s %s", code, out, errs)
	}
	if code, out, errs := recordsRun("--file", imported, "--private", "--format", "handoff"); code != exitOK || !strings.Contains(out, `"provenance":{"kind":"import","sourceRef":"import:bb:3f9c2a1b@2030-01-04"`) {
		t.Errorf("records handoff: %d %s %s", code, out, errs)
	}
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"cortex", "due", "--at", "wake"}, []string{"rerun-export", "example-run-reconcile"}},
		{[]string{"cortex", "recall", "--query", "changelog entries describe"}, []string{"imported.md"}},
		{[]string{"cortex", "index", "check"}, []string{"records_unread=false"}},
		{[]string{"cortex", "dedupe", "propose"}, []string{"items=5"}},
		{[]string{"cortex", "obligation", "resolve", "--id", "rerun-export", "--ref", "example-run", "--note", "Reran the fictional export check", "--evidence", "test_run"}, nil},
	} {
		code, out, errs := f.run(c.args...)
		if code != exitOK {
			t.Errorf("%v: %d %s %s", c.args, code, out, errs)
		}
		for _, want := range c.want {
			if !strings.Contains(out, want) {
				t.Errorf("%v lacks %q:\n%s", c.args, want, out)
			}
		}
	}
	if b, err := os.ReadFile(imported); err != nil || !strings.HasPrefix(string(b), importedMemoryRecords) {
		t.Fatalf("resolving rewrote the imported records: %v\n%s", err, b)
	}
}

func TestStudioMemoryServesTheImportProvenanceKind(t *testing.T) {
	_, records, _ := obligationsSetup(t)
	dir := filepath.Dir(records)
	if err := os.WriteFile(filepath.Join(dir, "imported.md"), []byte(importedMemoryRecords), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := readStudioMemoryDir(studioMemoryProject{dir: dir, slug: "example", name: "example"}, time.Date(2030, 1, 10, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.record("release-window")
	if err != nil || r.Provenance.Source != "import:bb:3f9c2a1b@2030-01-04" || r.Words != "releases go out on thursdays" || r.Kind != "decision" {
		t.Errorf("record: %+v %v", r, err)
	}
	if d := s.decisions(); len(d.Items) != 2 {
		t.Errorf("decisions: %+v", d)
	}
	if got := s.recall("changelog entries"); len(got.Results) == 0 || got.Results[0].File != "imported.md" {
		t.Errorf("recall: %+v", got)
	}
	if due, err := s.due(); err != nil || len(due.Items) != 3 {
		t.Errorf("due: %+v %v", due, err)
	}
}

func TestAcceptingAnImportStillWritesRecordsOlderBuildsRead(t *testing.T) {
	w := newImportWorld(t)
	w.write(t, "rule-a.md", importNote("rule-a", "fact", "Changelog says what changed for a user", "agent_claim", "", ""))
	claimed := strings.Replace(importNote("rule-b", "fact", "Release notes stay short", "import", "", ""), `"schemaVersion":1`, `"schemaVersion":3`, 1)
	w.write(t, "rule-b.md", claimed)
	if code, out, errs := w.f.run("cortex", "import", "done"); code != exitFailed || !strings.Contains(out, "rejected rule-b.md: refused_provenance") {
		t.Fatalf("a proposal claiming the import kind: %d %s %s", code, out, errs)
	}
	if code, _, errs := w.f.run("cortex", "import", "review", "--accept", "rule-a.md", "--digest", importDigests(t, w.f).AcceptDigests["rule-a.md"]); code != exitOK {
		t.Fatal(errs)
	}
	note, err := os.ReadFile(filepath.Join(w.memDir, "rule-a.md"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: "rule-a.md", Content: note}})
	if err != nil || len(res.Records) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if r := res.Records[0]; r.SchemaVersion != 1 || r.Provenance.Kind != cortexrecords.ProvenanceAgentClaim || r.Provenance.SourceRef != w.src {
		t.Fatalf("accepted record: %+v", r.Record)
	}
}
