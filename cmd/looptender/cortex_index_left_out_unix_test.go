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

	var gaps, gapErrs bytes.Buffer
	run(context.Background(), []string{"cortex", "check", "--memory", memDir, "--private"}, &gaps, &gapErrs)
	if !strings.Contains(gaps.String(), "note_not_indexed=3") {
		t.Fatalf("cortex check read the key: %s %s", gaps.String(), gapErrs.String())
	}
}
