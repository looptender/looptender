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

func TestCortexIndexCheckCountsNotesLeftOutOnPurpose(t *testing.T) {
	_, memDir := indexFixture(t)
	write := func(name, mark, typ, body string) {
		t.Helper()
		text := "---\nname: " + name + "\ndescription: Example page " + name + "\n" + mark + "metadata:\n  type: " + typ + "\n---\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(memDir, name+".md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	decision := "```cortex-record\n" +
		`{"schemaVersion":1,"id":"theme-v1","kind":"person_decision","scope":"example/project","claim":"example theme is blue","status":"active","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"recorded_person_statement","sourceRef":"example-source:v1","verbatimStatement":"fictional words"}}` +
		"\n```"
	write("spring-results", "", "project", "Text.")
	write("theme", "", "project", decision)

	_, out, _ := runIndex("check", "--memory-dir", memDir)
	for _, want := range []string{"unindexed_note=3 ", "\nnotes left out on purpose=0\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no marks: output lacks %q:\n%s", want, out)
		}
	}

	write("spring-results", "left_out_of_index: old results\n", "project", "Text.")
	write("theme", "left_out_of_index: history\n", "project", decision)
	before := dedupeMemoryStamp(t, memDir)
	code, out, errs := runIndex("check", "--memory-dir", memDir)
	if code != exitOK {
		t.Fatalf("check: %d %s", code, errs)
	}
	for _, want := range []string{
		"unindexed_note=1 ",
		"left_out_but_indexed=0 left_out_rule=1 left_out_unreadable=0",
		"\nnotes left out on purpose=1; add --left-out to list them with their reasons\n",
		"left_out_rule action=add_index_line_and_remove_mark",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "spring-results") || strings.Contains(out, "old results") {
		t.Fatalf("default output names a note:\n%s", out)
	}
	code, out, _ = runIndex("check", "--memory-dir", memDir, "--left-out")
	if code != exitOK || !strings.Contains(out, "\nnotes left out on purpose=1\n  spring-results.md: old results\n") || strings.Contains(out, "theme") {
		t.Fatalf("--left-out: %d\n%s", code, out)
	}
	for _, listed := range []bool{false, true} {
		args := []string{"check", "--memory-dir", memDir, "--json"}
		if listed {
			args = append(args, "--left-out")
		}
		_, out, _ = runIndex(args...)
		var report struct {
			LeftOut      int
			LeftOutNotes []struct{ Path, Reason string }
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil || report.LeftOut != 1 || (len(report.LeftOutNotes) == 1) != listed {
			t.Fatalf("json: %v %s", err, out)
		}
	}
	if after := dedupeMemoryStamp(t, memDir); after != before {
		t.Fatal("memory files changed")
	}

}

func TestCortexCheckAgreesWithIndexCheckAboutMarks(t *testing.T) {
	_, memDir := indexFixture(t)
	record := func(id, kind, provenance, extra string) string {
		return "```cortex-record\n" + `{"schemaVersion":1,"id":"` + id + `","kind":"` + kind + `","scope":"example/project","claim":"example theme is blue","status":"active","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"` + provenance + `","sourceRef":"example-source:v1"` + extra + "}}\n```"
	}
	person := `,"verbatimStatement":"fictional words"`
	successor := strings.Replace(record("theme-v2", "fact", "agent_claim", ""), `"}}`, `"},"supersedes":["theme-v1"]}`, 1)
	index := "- [Listed](listed.md) — example\n"
	for _, c := range []struct {
		name, mark, typ, body, more string
		indexed                     bool
		listed                      bool
	}{
		{name: "not marked", typ: "project", body: "Text.", listed: true},
		{name: "plain note", mark: "old results", typ: "project", body: "Text."},
		{name: "unreadable mark", mark: "true", typ: "project", body: "Text.", listed: true},
		{name: "rule by type", mark: "history", typ: "feedback", body: "Text.", listed: true},
		{name: "decision record", mark: "history", typ: "project", body: record("theme-v1", "person_decision", "recorded_person_statement", person), listed: true},
		{name: "replaced decision", mark: "history", typ: "project", body: record("theme-v1", "person_decision", "recorded_person_statement", person), more: successor},
		{name: "replaced decision in a feedback note", mark: "history", typ: "feedback", body: record("theme-v1", "person_decision", "recorded_person_statement", person), more: successor},
		{name: "records unread", mark: "history", typ: "project", body: "```cortex-record\n{}\n```", listed: true},
		{name: "marked but indexed", mark: "history", typ: "project", body: "Text.", indexed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(filepath.Dir(memDir), strings.ReplaceAll(c.name, " ", "-"))
			mark := ""
			if c.mark != "" {
				mark = "left_out_of_index: " + c.mark + "\n"
			}
			lines := index
			if c.indexed {
				lines += "- [Page](page.md) — example\n"
			}
			for name, text := range map[string]string{
				"MEMORY.md":        lines,
				"listed.md":        "---\nname: listed\ndescription: Example listed page\n---\nText.\n",
				"page.md":          "---\nname: page\ndescription: Example page\n" + mark + "metadata:\n  type: " + c.typ + "\n---\n" + c.body + "\n",
				"records/other.md": "# Fictional\n\n" + c.more + "\n",
			} {
				p := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := dedupeMemoryStamp(t, dir)
			var out, errs bytes.Buffer
			code := run(context.Background(), []string{"cortex", "check", "--memory", dir, "--private"}, &out, &errs)
			wantCode, wantCount := exitOK, "note_not_indexed=0 "
			if c.listed {
				wantCode, wantCount = exitCortexGaps, "note_not_indexed=1 "
			}
			if code != wantCode || !strings.Contains(out.String(), wantCount) {
				t.Fatalf("cortex check: %d, want %d with %s\n%s%s", code, wantCode, wantCount, out.String(), errs.String())
			}
			_, text, _ := runIndex("check", "--memory-dir", dir)
			if listed := strings.Contains(text, " unindexed_note=1 ") || strings.Contains(text, " left_out_rule=1 "); listed != c.listed {
				t.Fatalf("cortex index check disagrees, want listed=%t:\n%s", c.listed, text)
			}
			if after := dedupeMemoryStamp(t, dir); after != before {
				t.Fatal("a check changed a file")
			}
		})
	}
	t.Run("a mark in a note index check cannot read", func(t *testing.T) {
		dir := filepath.Join(filepath.Dir(memDir), "large-note")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{
			"MEMORY.md": "",
			"page.md":   "---\nname: page\ndescription: Example page\nleft_out_of_index: history\nmetadata:\n  type: project\n---\n" + strings.Repeat("Text.\n", cortexIndexMaxFileBytes/6),
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var out, errs bytes.Buffer
		if code := run(context.Background(), []string{"cortex", "check", "--memory", dir}, &out, &errs); code != exitCortexGaps {
			t.Fatalf("%d %s%s", code, out.String(), errs.String())
		}
	})
}
