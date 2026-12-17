package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/laneoverhead"
)

func laneWorkFile(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "laneoverhead", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func runLaneWorkExport(t *testing.T, capture, bindings []byte, want int) []byte {
	t.Helper()
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "private-capture"), filepath.Join(dir, "private-bindings")}
	for i, raw := range [][]byte{capture, bindings} {
		if raw != nil {
			if err := os.WriteFile(files[i], raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	var out, diag bytes.Buffer
	code := run(context.Background(), []string{"usage-overhead", "--export", "--assignments", files[0], "--bindings", files[1]}, &out, &diag)
	if code != want || (want != 0 && (out.Len() != 0 || diag.Len() == 0)) || (want == 0 && diag.Len() != 0) {
		t.Fatalf("exit %d stdout %s stderr %s", code, &out, &diag)
	}
	for _, s := range []string{dir, "private", "thr_example", "assignment_", "goal_", "example-scope", "example-review", "usage-1", "secret"} {
		if strings.Contains(out.String()+diag.String(), s) {
			t.Fatal("private data escaped")
		}
	}
	return out.Bytes()
}

func TestUsageOverheadExportRoundTrip(t *testing.T) {
	raw := runLaneWorkExport(t, laneWorkFile(t, "capture"), laneWorkFile(t, "bindings"), exitOK)
	x := parseLaneWorkExport(raw)
	if x.Version != 1 || len(x.Attempts) != 3 || x.Attempts[1].AssignedLane != "lane-1" || x.Attempts[1].Lane != "lane-2" || x.Attempts[1].Revision != 2 || x.Attempts[1].Outcome != "unknown" || !bytes.Contains(raw, []byte(`"tokens":{"input":null,"output":null}`)) {
		t.Fatalf("export: %s", raw)
	}
	path := filepath.Join(t.TempDir(), "lane-work.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	report := func(args ...string) usageOverheadReport {
		t.Helper()
		var out, diag bytes.Buffer
		var r usageOverheadReport
		if run(context.Background(), append([]string{"usage-overhead"}, args...), &out, &diag) != 0 || json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatalf("report: %s %s", &out, &diag)
		}
		return r
	}
	r := report("--evidence", path).Report
	if r == nil || r.Status != "attributed" || r.Attempts != 3 || r.Accepted != 0 || len(r.Assignments) != 1 || r.Assignments[0].RecordedTokens != 49 || r.Assignments[0].AttemptsWithTokens != 2 || r.Assignments[0].ReworkTokens != 35 {
		t.Fatalf("attribution: %+v", r)
	}
	var duplicates int
	for _, c := range r.Categories {
		if c.Name == laneoverhead.DuplicateAssignment {
			duplicates = c.Attempts
		}
	}
	if duplicates != 1 {
		t.Fatal("working lane substituted for recorded owner")
	}
	c := report("--baseline", path, "--candidate", path).Comparison
	if c == nil || c.Status != "incomplete token coverage" || c.RecordedTokenDelta != nil {
		t.Fatalf("comparison: %+v", c)
	}
}

func TestUsageOverheadExportRefusesBindings(t *testing.T) {
	capture, bindings := laneWorkFile(t, "capture"), laneWorkFile(t, "bindings")
	for old, replacement := range map[string]string{
		`"version": 1`:               `"version": 2`,
		`"recordRevision": 2`:        `"recordRevision": 1`,
		`assignment_1`:               `assignment_2`,
		`"assignmentRevision": 2`:    `"assignmentRevision": 1`,
		`"declaredParallel": false,`: "",
		`"attempt": "attempt-1"`:     `"attempt":"attempt-9","attempt":"attempt-1"`,
		`"kind"`:                     `"Kind"`,
		`"lane": "lane-1"`:           `"lane":"lane-1","assignedLane":"lane-1"`,
		`"input": 10`:                `"cached":3,"input":10`,
		`"output": 4`:                `"output":4,"prompt":"secret"`,
		`"workload-1"`:               `"/private/example"`,
		`"usage-2"`:                  `"usage-1"`,
		`"thr_example_next"`:         `"thr_example_missing"`,
	} {
		t.Run(old, func(t *testing.T) {
			b := bytes.Replace(bindings, []byte(old), []byte(replacement), 1)
			if bytes.Equal(b, bindings) {
				t.Fatal("fixture edit failed")
			}
			runLaneWorkExport(t, capture, b, exitFailed)
		})
	}
	for _, bad := range [][]byte{nil, append(bytes.Clone(bindings), '[', ']'), bytes.Repeat([]byte(" "), usageEvidenceLimit+1)} {
		runLaneWorkExport(t, capture, bad, exitFailed)
	}
	runLaneWorkExport(t, nil, bindings, exitFailed)
	runLaneWorkExport(t, append(bytes.Clone(capture), ' '), bindings, exitFailed)
}

func TestUsageOverheadExportRefusesInvalidPinnedCapture(t *testing.T) {
	capture, bindings := laneWorkFile(t, "capture"), laneWorkFile(t, "bindings")
	pin := fmt.Sprintf("%x", sha256.Sum256(capture))
	for old, replacement := range map[string]string{
		`"version": 1`:                     `"version": 2`,
		`"generation": 1`:                  `"generation": 2`,
		`"revision": 1`:                    `"revision": 2`,
		`"revision": 2, "handoffRevision"`: `"revision": 1, "handoffRevision"`,
		`"revision": 1, "handoffRevision"`: `"revision": 2, "handoffRevision"`,
		`"observed_direct_children"`:       `"partial"`,
		`"archived": false`:                `"archived":true,"archived":false`,
		`"scopeRefs"`:                      `"ScopeRefs"`,
		`"lane": "thr_example_next"`:       `"lane":""`,
		`"acknowledged": 0`:                `"prompt":"secret"`,
		`"example-review"`:                 `"\ud800"`,
		`"example-scope"`:                  `"secret"` + strings.Repeat(" ", usageEvidenceLimit),
	} {
		t.Run(old, func(t *testing.T) {
			b := bytes.Replace(capture, []byte(old), []byte(replacement), 1)
			if bytes.Equal(b, capture) {
				t.Fatal("fixture edit failed")
			}
			updated := bytes.Replace(bindings, []byte(pin), fmt.Appendf(nil, "%x", sha256.Sum256(b)), 1)
			runLaneWorkExport(t, b, updated, exitFailed)
		})
	}
}

func TestUsageOverheadExportFitsEvidenceReader(t *testing.T) {
	capture := laneWorkFile(t, "capture")
	var b laneoverhead.Bindings
	if err := json.Unmarshal(laneWorkFile(t, "bindings"), &b); err != nil {
		t.Fatal(err)
	}
	b.Attempts = nil
	for i := range laneoverhead.MaxAttempts {
		start := b.From.Add(time.Duration(i) * time.Second)
		b.Attempts = append(b.Attempts, laneoverhead.AttemptBinding{
			ID: fmt.Sprintf("attempt-%d", i+1), Assignment: "task-1", Revision: 2,
			Lane: "lane-1", Kind: "startup", Started: start, Ended: start.Add(time.Second),
		})
	}
	raw, err := json.Marshal(b)
	if err != nil || len(raw) > usageEvidenceLimit {
		t.Fatalf("bindings must fit: %d %v", len(raw), err)
	}
	runLaneWorkExport(t, capture, raw, exitFailed)
	b.Attempts = b.Attempts[:400]
	raw, err = json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if x := parseLaneWorkExport(runLaneWorkExport(t, capture, raw, exitOK)); len(x.Attempts) != 400 {
		t.Fatal("smaller export did not round trip")
	}
}

func TestUsageOverheadRejectsReintroducedAssignment(t *testing.T) {
	var r control.AssignmentRecord
	if err := json.Unmarshal(laneWorkFile(t, "capture"), &r); err != nil {
		t.Fatal(err)
	}
	first := r.Revisions[0]
	complete := first
	complete.Revision = 2
	complete.Rows = []control.AssignmentRow{first.Rows[0]}
	row := &complete.Rows[0]
	row.HandoffRevision = 1
	row.Handoff = &control.AssignmentHandoff{Assignment: row.Spec.ID, AssignmentRevision: 1, DeclaredBy: row.Spec.Lane, DeclaredAt: first.RecordedAt, Outcome: "complete", Blocker: "none", Availability: "available", EvidenceRefs: []string{"example"}}
	ack := complete
	ack.Revision = 3
	ack.Rows = []control.AssignmentRow{*row}
	ack.Rows[0].Acknowledged = 1
	removed := ack
	removed.Revision = 4
	removed.Rows = []control.AssignmentRow{}
	removed.Inventory.Lanes = []control.AssignmentLane{}
	r.Revisions = []control.AssignmentRevision{first, complete, ack, removed}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := control.LaneOverheadRows(raw, r.ID, 4); err != nil || len(rows) != 0 {
		t.Fatal("valid retirement refused")
	}
	first.Revision = 5
	first.RecordedAt = first.RecordedAt.Add(time.Minute)
	r.Revisions = append(r.Revisions, first)
	raw, err = json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.LaneOverheadRows(raw, r.ID, 5); err == nil {
		t.Fatal("retired assignment reused at revision one")
	}
}
