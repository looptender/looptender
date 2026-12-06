package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestCortexRecordsReviseDryRunAndApply builds a fictional accepted chain
// with the append command, whose source record supersedes an older fact, and
// checks that revise proposes a note only where the old wording is, writes
// nothing without --apply and the reviewed plan digest, and is idempotent.
func TestCortexRecordsReviseDryRunAndApply(t *testing.T) {
	dir := appendDir(t)
	mem := filepath.Join(dir, "memory")
	if err := os.Mkdir(mem, 0700); err != nil {
		t.Fatal(err)
	}
	recs := appendFixture(t)
	old := map[string]any{
		"schemaVersion": 1, "id": "fictional-secret-old-fact", "kind": "fact", "scope": "example/project",
		"claim": "Lanes hand off at \"about 300k tokens of context\".", "status": "active", "observedAt": "2026-01-01T00:00:00Z",
		"provenance": map[string]any{"kind": "agent_claim", "sourceRef": mem + "/lane-habits.md#handoff"},
	}
	recs[0]["supersedes"] = []any{old["id"]}
	var blocks strings.Builder
	for _, r := range []map[string]any{old, recs[0]} {
		b, _ := json.Marshal(r)
		blocks.WriteString("```cortex-record\n" + string(b) + "\n```\n\n")
	}
	feedback := filepath.Join(mem, "feedback.md")
	if err := os.WriteFile(feedback, []byte(blocks.String()), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 5; i++ {
		if code, _, stderr := recordsRun("append", "--file", feedback, "--record", writeRecordJSON(t, dir, recs[i])); code != 0 {
			t.Fatalf("append %d: %d %q", i, code, stderr)
		}
	}
	habits := filepath.Join(mem, "lane-habits.md")
	habitsBefore := "# Lane habits\n\nA lane hands off at about 300k tokens of context.\n"
	nearMiss := filepath.Join(mem, "near-miss.md")
	for p, s := range map[string]string{habits: habitsBefore, nearMiss: "Hand off at about 400k tokens of context.\n"} {
		if err := os.WriteFile(p, []byte(s), 0640); err != nil {
			t.Fatal(err)
		}
	}
	feedbackBefore, _ := os.ReadFile(feedback)
	unchanged := func(when string) {
		t.Helper()
		for p, want := range map[string]string{habits: habitsBefore, nearMiss: "Hand off at about 400k tokens of context.\n", feedback: string(feedbackBefore)} {
			if got, _ := os.ReadFile(p); string(got) != want {
				t.Fatalf("%s: %s changed", when, filepath.Base(p))
			}
		}
	}

	code, out, stderr := recordsRun("revise", "--file", feedback, "--memory-dir", mem)
	if code != 0 || stderr != "" || !strings.Contains(out, "revisions mode=dry_run proposed=1 notes=1 already_noted=0 unmatched=0 skipped=0 accepted_proposals=1 superseded_records=1\n") || strings.Contains(out, "fictional-secret") || strings.Contains(out, "lane-habits") {
		t.Fatalf("default: %d %q %q", code, out, stderr)
	}
	code, out, _ = recordsRun("revise", "--file", feedback, "--memory-dir", mem, "--private")
	plan := regexp.MustCompile(`(?m)^plan (sha256:[0-9a-f]{64})$`).FindStringSubmatch(out)
	if code != 0 || plan == nil || !strings.Contains(out, "--- a/lane-habits.md\n") || !strings.Contains(out, "+> <!-- cortex-revision old=fictional-secret-old-fact new=fictional-secret-source-v1 -->\n") || strings.Contains(out, "near-miss") {
		t.Fatalf("private: %d %q", code, out)
	}
	code, out, _ = recordsRun("revise", "--file", feedback, "--memory-dir", mem, "--private", "--json")
	var private struct {
		Plan      string `json:"plan"`
		Revisions []struct {
			Note string `json:"note"`
			Via  string `json:"via"`
		} `json:"revisions"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &private) != nil || private.Plan != plan[1] || len(private.Revisions) != 1 || private.Revisions[0].Note != "lane-habits.md" || private.Revisions[0].Via != "source_ref" {
		t.Fatalf("private json: %d %q", code, out)
	}
	unchanged("dry runs")

	for _, args := range [][]string{
		{"revise", "--file", feedback, "--memory-dir", mem, "--apply"},
		{"revise", "--file", feedback, "--memory-dir", mem, "--plan", plan[1]},
		{"revise", "--file", feedback, "--memory-dir", "relative"},
		{"revise", "--memory-dir", mem},
	} {
		if code, _, stderr := recordsRun(args...); code != exitUsage || stderr != "cortex records revise: invalid_arguments\n" {
			t.Fatalf("%v: %d %q", args, code, stderr)
		}
	}
	if code, _, stderr := recordsRun("revise", "--file", feedback, "--memory-dir", mem, "--apply", "--plan", "sha256:"+strings.Repeat("0", 64)); code != 1 || stderr != "cortex records revise: plan_changed\n" {
		t.Fatalf("stale plan: %d %q", code, stderr)
	}
	unchanged("refused applies")

	code, out, stderr = recordsRun("revise", "--file", feedback, "--memory-dir", mem, "--apply", "--plan", plan[1])
	if code != 0 || stderr != "" || !strings.Contains(out, "revisions mode=applied proposed=1 notes=1 ") {
		t.Fatalf("apply: %d %q %q", code, out, stderr)
	}
	got, _ := os.ReadFile(habits)
	if !strings.HasPrefix(string(got), habitsBefore+"\n> Superseded 2026-01-01 by Cortex record fictional-secret-source-v1 (disposition fictional-secret-") || !strings.HasSuffix(string(got), "-->\n") {
		t.Fatalf("revised note = %q", got)
	}
	if info, _ := os.Stat(habits); info.Mode().Perm() != 0640 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
	for p, want := range map[string]string{nearMiss: "Hand off at about 400k tokens of context.\n", feedback: string(feedbackBefore)} {
		if b, _ := os.ReadFile(p); string(b) != want {
			t.Fatalf("%s changed by apply", filepath.Base(p))
		}
	}
	code, out, _ = recordsRun("revise", "--file", feedback, "--memory-dir", mem)
	if code != 0 || !strings.Contains(out, "proposed=0 notes=0 already_noted=1 ") {
		t.Fatalf("after apply: %d %q", code, out)
	}
}

// reviseSetup writes a fictional accepted chain into mem/feedback.md whose
// old record's sourceRef is ref, and returns the records file path.
func reviseSetup(t *testing.T, dir, mem, ref string) string {
	t.Helper()
	recs := appendFixture(t)
	old := map[string]any{
		"schemaVersion": 1, "id": "fictional-secret-old-fact", "kind": "fact", "scope": "example/project",
		"claim": "Lanes hand off at \"about 300k tokens of context\".", "status": "active", "observedAt": "2026-01-01T00:00:00Z",
		"provenance": map[string]any{"kind": "agent_claim", "sourceRef": ref},
	}
	recs[0]["supersedes"] = []any{old["id"]}
	var blocks strings.Builder
	for _, r := range []map[string]any{old, recs[0]} {
		b, _ := json.Marshal(r)
		blocks.WriteString("```cortex-record\n" + string(b) + "\n```\n\n")
	}
	feedback := filepath.Join(mem, "feedback.md")
	if err := os.WriteFile(feedback, []byte(blocks.String()), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 5; i++ {
		if code, _, stderr := recordsRun("append", "--file", feedback, "--record", writeRecordJSON(t, dir, recs[i])); code != 0 {
			t.Fatalf("append %d: %d %q", i, code, stderr)
		}
	}
	return feedback
}

func TestCortexRecordsReviseRefusesNoteChangedAfterReview(t *testing.T) {
	dir := appendDir(t)
	mem := filepath.Join(dir, "memory")
	if err := os.Mkdir(mem, 0700); err != nil {
		t.Fatal(err)
	}
	feedback := reviseSetup(t, dir, mem, "lane-habits.md")
	habits := filepath.Join(mem, "lane-habits.md")
	if err := os.WriteFile(habits, []byte("# Lane habits\n\nA lane hands off at about 300k tokens of context.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := recordsRun("revise", "--file", feedback, "--memory-dir", mem, "--private")
	plan := regexp.MustCompile(`(?m)^plan (sha256:[0-9a-f]{64})$`).FindStringSubmatch(out)
	if plan == nil {
		t.Fatalf("no plan: %q", out)
	}
	// Same line count, same anchor paragraph, so the diff is unchanged; only
	// the heading differs from what was reviewed.
	edited := "# Lane habits, reworded\n\nA lane hands off at about 300k tokens of context.\n"
	if err := os.WriteFile(habits, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := recordsRun("revise", "--file", feedback, "--memory-dir", mem, "--apply", "--plan", plan[1]); code != 1 || stderr != "cortex records revise: plan_changed\n" {
		t.Fatalf("apply after edit: %d %q", code, stderr)
	}
	if got, _ := os.ReadFile(habits); string(got) != edited {
		t.Fatalf("note written: %q", got)
	}
}

// Notes outside the memory directory, behind a symbolic link or under a
// hidden component are never read or written.
func TestCortexRecordsReviseStaysInsideMemoryDir(t *testing.T) {
	stale := "A lane hands off at about 300k tokens of context.\n"
	for name, tc := range map[string]struct {
		ref   string
		setup func(t *testing.T, dir, mem string)
		code  int
		err   string
	}{
		"parent ref":       {ref: "../outside.md"},
		"absolute outside": {ref: "OUTSIDE"},
		"hidden component": {ref: ".private/x.md", setup: func(t *testing.T, dir, mem string) {
			if err := os.MkdirAll(filepath.Join(mem, ".private"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(mem, ".private", "x.md"), []byte(stale), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		"named top-level symlink": {ref: "linked.md", code: 1, err: "cortex records revise: note_read_refused\n", setup: func(t *testing.T, dir, mem string) {
			if err := os.Symlink(filepath.Join(dir, "outside.md"), filepath.Join(mem, "linked.md")); err != nil {
				t.Fatal(err)
			}
		}},
		"unnamed top-level symlink": {ref: "missing.md", setup: func(t *testing.T, dir, mem string) {
			if err := os.Symlink(filepath.Join(dir, "outside.md"), filepath.Join(mem, "linked.md")); err != nil {
				t.Fatal(err)
			}
		}},
		"symlinked directory": {ref: "sub/outside.md", code: 1, err: "cortex records revise: note_read_refused\n", setup: func(t *testing.T, dir, mem string) {
			if err := os.Symlink(dir, filepath.Join(mem, "sub")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := appendDir(t)
			mem := filepath.Join(dir, "memory")
			if err := os.Mkdir(mem, 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(dir, "outside.md")
			if err := os.WriteFile(outside, []byte(stale), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				tc.setup(t, dir, mem)
			}
			ref := tc.ref
			if ref == "OUTSIDE" {
				ref = outside
			}
			feedback := reviseSetup(t, dir, mem, ref)
			code, out, stderr := recordsRun("revise", "--file", feedback, "--memory-dir", mem, "--private")
			if code != tc.code || stderr != tc.err {
				t.Fatalf("revise: %d %q %q", code, out, stderr)
			}
			if code == 0 && !strings.Contains(out, " proposed=0 notes=0 ") {
				t.Fatalf("proposed outside the directory: %q", out)
			}
			if got, _ := os.ReadFile(outside); string(got) != stale {
				t.Fatalf("outside note changed: %q", got)
			}
		})
	}
}
