package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// appendFixture splits the fictional fixture into its five record bodies.
func appendFixture(t *testing.T) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../internal/cortexrecords/testdata/feedback.md")
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, m := range regexp.MustCompile("(?s)```cortex-record\n(.*?)\n```").FindAllStringSubmatch(string(raw), -1) {
		var obj map[string]any
		if err := json.Unmarshal([]byte(m[1]), &obj); err != nil {
			t.Fatal(err)
		}
		// Supplied IDs carry a marker so a leak into default output shows.
		obj["id"] = "fictional-secret-" + obj["id"].(string)
		out = append(out, obj)
	}
	if len(out) != 5 {
		t.Fatalf("fixture has %d records", len(out))
	}
	fb := func(i int) map[string]any { return out[i]["feedback"].(map[string]any) }
	fb(2)["observationId"] = out[1]["id"]
	fb(2)["sourceIds"] = []any{out[0]["id"]}
	fb(3)["proposalId"] = out[2]["id"]
	fb(4)["evaluationId"] = out[3]["id"]
	delete(fb(3), "proposalBinding")
	delete(fb(4), "evaluationBinding")
	return out
}

func appendDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native no-follow reader and writer supported on Darwin/Linux only")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeRecordJSON(t *testing.T, dir string, obj map[string]any) string {
	t.Helper()
	b, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "next.json")
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCortexRecordsAppendLifecycle(t *testing.T) {
	dir := appendDir(t)
	recs := appendFixture(t)
	source, _ := json.Marshal(recs[0])
	memory := filepath.Join(dir, "memory.md")
	if err := os.WriteFile(memory, []byte("# Fictional memory\n\n```cortex-record\n"+string(source)+"\n```\n"), 0600); err != nil {
		t.Fatal(err)
	}
	memoryBefore, _ := os.ReadFile(memory)
	target := filepath.Join(dir, "feedback.md")
	if err := os.WriteFile(target, []byte("# Fictional feedback\n"), 0640); err != nil {
		t.Fatal(err)
	}
	// IDs differ from the fixture, so digests do too; the package test pins
	// the frozen values. Here a binding is present where the stage has one,
	// and the reader accepting the file shows each filled binding is current.
	wantBinding := map[int]bool{2: true, 3: true}
	wantStatus := map[int]string{1: "untested", 2: "proposed", 3: "proposed", 4: "accepted"}
	for i := 1; i < 5; i++ {
		rec := writeRecordJSON(t, dir, recs[i])
		code, out, stderr := recordsRun("append", "--file", target, "--context", memory, "--record", rec)
		if code != 0 || stderr != "" || strings.Contains(out, "fictional-secret") || !strings.HasPrefix(out, "appended feedback record stage=") {
			t.Fatalf("default append %d: %d %q %q", i, code, out, stderr)
		}
		// The private form names what was written; check it against a read.
		code, out, _ = recordsRun("--file", target, "--file", memory, "--format", "feedback", "--private", "--json")
		if code != 0 {
			t.Fatalf("read after append %d: %s", i, out)
		}
		var res struct {
			Feedback []struct{ ID, Stage, Binding, Status string }
		}
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		last := res.Feedback[len(res.Feedback)-1]
		if last.ID != recs[i]["id"] || last.Status != wantStatus[i] || (last.Binding != "") != wantBinding[i] {
			t.Fatalf("after append %d: %+v", i, last)
		}
	}
	if info, _ := os.Stat(target); info.Mode().Perm() != 0640 {
		t.Fatalf("mode not kept: %v", info.Mode())
	}
	if after, _ := os.ReadFile(memory); string(after) != string(memoryBefore) {
		t.Fatal("context file changed")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
	// Queue view: the accepted lifecycle leaves nothing open.
	code, out, _ := recordsRun("--file", target, "--file", memory, "--format", "queue")
	if code != 0 || !strings.Contains(out, "feedback_queue open=0 ") {
		t.Fatalf("queue: %d %q", code, out)
	}
}

func TestCortexRecordsAppendRefusalLeavesFileUnchanged(t *testing.T) {
	dir := appendDir(t)
	recs := appendFixture(t)
	var body strings.Builder
	for _, r := range recs[:3] {
		b, _ := json.Marshal(r)
		body.WriteString("```cortex-record\n" + string(b) + "\n```\n")
	}
	target := filepath.Join(dir, "feedback.md")
	if err := os.WriteFile(target, []byte(body.String()), 0600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(target)
	stale := recs[3]
	stale["feedback"].(map[string]any)["proposalBinding"] = "sha256:" + strings.Repeat("0", 64)
	cases := []struct {
		name   string
		record map[string]any
		code   string
	}{
		{"stale binding", stale, "stale_feedback_binding"},
		{"disposition out of order", recs[4], "dangling_reference"},
	}
	for _, c := range cases {
		rec := writeRecordJSON(t, dir, c.record)
		code, out, stderr := recordsRun("append", "--file", target, "--record", rec)
		if code != 1 || out != "" || stderr != "cortex records append: "+c.code+"\n" {
			t.Fatalf("%s: %d %q %q", c.name, code, out, stderr)
		}
		code, out, _ = recordsRun("append", "--file", target, "--record", rec, "--private", "--json")
		if code != 1 || !strings.Contains(out, `"code":"`+c.code+`"`) || !strings.Contains(out, "fictional-secret") {
			t.Fatalf("%s private: %d %q", c.name, code, out)
		}
		if after, _ := os.ReadFile(target); string(after) != string(before) {
			t.Fatalf("%s: file changed on refusal", c.name)
		}
	}
	code, out, _ := recordsRun("--file", target, "--format", "queue", "--json")
	if code != 0 || strings.TrimSpace(out) != `{"open":1,"needsProposal":0,"needsEvaluation":1,"needsDisposition":0,"needsReconcile":0}` {
		t.Fatalf("queue counts: %q", out)
	}
	code, out, _ = recordsRun("--file", target, "--format", "queue", "--private")
	if code != 0 || !strings.Contains(out, `"next": "evaluation"`) || !strings.Contains(out, `"id": "fictional-secret-proposal-v1"`) {
		t.Fatalf("queue rows: %q", out)
	}
	for _, args := range [][]string{
		{"append", "--file", target},
		{"append", "--file", "relative.md", "--record", "/x.json"},
		{"append", "--file", target, "--record", filepath.Join(dir, "next.txt")},
		{"append", "--file", target, "--context", target, "--record", filepath.Join(dir, "next.json")},
	} {
		if code, _, _ := recordsRun(args...); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
	if after, _ := os.ReadFile(target); string(after) != string(before) {
		t.Fatal("file changed by refused arguments")
	}
}

func TestCortexRecordsAppendRefusesSymlinkTarget(t *testing.T) {
	dir := appendDir(t)
	recs := appendFixture(t)
	real := filepath.Join(dir, "real.md")
	if err := os.WriteFile(real, nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.md")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	rec := writeRecordJSON(t, dir, recs[1])
	if code, _, stderr := recordsRun("append", "--file", link, "--record", rec); code != 1 || stderr != "cortex records append: file_read_refused\n" {
		t.Fatalf("symlink target: %d %q", code, stderr)
	}
}
