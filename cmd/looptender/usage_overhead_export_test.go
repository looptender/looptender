package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/laneoverhead"
	"github.com/looptender/looptender/internal/testpath"
)

func laneWorkFile(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "laneoverhead", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.ReplaceAll(raw, []byte("/private/example"), []byte(testpath.InJSON(testpath.Abs("/private/example"))))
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
	if runtime.GOOS == "windows" {
		if code != exitFailed || out.Len() != 0 || diag.Len() == 0 {
			t.Fatalf("exit %d stdout %s stderr %s", code, &out, &diag)
		}
		t.Skip("documented in docs/windows.md: usage-overhead reads no files on Windows")
	}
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

func laneWorkReport(t *testing.T, args ...string) usageOverheadReport {
	t.Helper()
	var out, diag bytes.Buffer
	var r usageOverheadReport
	if run(context.Background(), append([]string{"usage-overhead"}, args...), &out, &diag) != 0 || json.Unmarshal(out.Bytes(), &r) != nil {
		t.Fatalf("report: %s %s", &out, &diag)
	}
	return r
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
	r := laneWorkReport(t, "--evidence", path).Report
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
	c := laneWorkReport(t, "--baseline", path, "--candidate", path).Comparison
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
		`"version": 1`:                         `"version": 2`,
		`"generation": 1`:                      `"generation": 2`,
		`"revision": 1`:                        `"revision": 2`,
		`"revision": 2, "handoffRevision"`:     `"revision": 1, "handoffRevision"`,
		`"revision": 1, "handoffRevision"`:     `"revision": 2, "handoffRevision"`,
		`"recordedAt": "2026-01-05T08:30:00Z"`: `"recordedAt": "2026-01-05T09:00:00.0000000001Z"`,
		`"observedAt": "2026-01-05T08:00:00Z"`: `"observedAt": "2026-01-05T09:00:00+00:60"`,
		`"observed_direct_children"`:           `"partial"`,
		`"archived": false`:                    `"archived":true,"archived":false`,
		`"scopeRefs"`:                          `"ScopeRefs"`,
		`"lane": "thr_example_next"`:           `"lane":""`,
		`"acknowledged": 0`:                    `"prompt":"secret"`,
		`"example-review"`:                     `"\ud800"`,
		`"example-scope"`:                      `"secret"` + strings.Repeat(" ", usageEvidenceLimit),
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

func runPinnedLaneWork(t *testing.T, r control.AssignmentRecord, want int) laneoverhead.Export {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var b laneoverhead.Bindings
	if err := json.Unmarshal(laneWorkFile(t, "bindings"), &b); err != nil {
		t.Fatal(err)
	}
	b.CaptureSHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	b.RecordRevision = len(r.Revisions)
	bindings, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return parseLaneWorkExport(runLaneWorkExport(t, raw, bindings, want))
}

func TestUsageOverheadExportInventoryCoverage(t *testing.T) {
	for i, revision := range []string{"prior", "current"} {
		t.Run(revision, func(t *testing.T) {
			var r control.AssignmentRecord
			if err := json.Unmarshal(laneWorkFile(t, "capture"), &r); err != nil {
				t.Fatal(err)
			}
			rev := &r.Revisions[i]
			for n := 1; n < inventoryMaxLanes; n++ {
				row := r.Revisions[0].Rows[0]
				row.Spec.ID = fmt.Sprintf("task-%03d", n)
				row.Spec.Lane = fmt.Sprintf("thr_example_z%03d", n)
				for j := range r.Revisions {
					r.Revisions[j].Rows = append(r.Revisions[j].Rows, row)
				}
				rev.Inventory.Lanes = append(rev.Inventory.Lanes, control.AssignmentLane{Thread: row.Spec.Lane, Execution: "idle"})
			}
			t.Run("full listing", func(t *testing.T) {
				runPinnedLaneWork(t, r, exitFailed)
			})
			rev.Inventory.Lanes = rev.Inventory.Lanes[:inventoryMaxLanes-1]
			t.Run("one unobserved row", func(t *testing.T) {
				runPinnedLaneWork(t, r, exitOK)
			})
			t.Run("coordinator listed as child", func(t *testing.T) {
				for j := range r.Revisions {
					r.Revisions[j].Binding.Coordinator = rev.Inventory.Lanes[0].Thread
				}
				runPinnedLaneWork(t, r, exitFailed)
			})
		})
	}
}

func TestUsageOverheadExportOwnershipHistory(t *testing.T) {
	var r control.AssignmentRecord
	if err := json.Unmarshal(laneWorkFile(t, "capture"), &r); err != nil {
		t.Fatal(err)
	}
	first, current := r.Revisions[0], r.Revisions[1]
	start := current.RecordedAt.Add(30 * time.Minute)
	current.RecordedAt = start
	r.Revisions[1] = current
	handoff := func(row control.AssignmentRow, at time.Time) control.AssignmentRow {
		row.HandoffRevision = 1
		row.Handoff = &control.AssignmentHandoff{
			Assignment: row.Spec.ID, AssignmentRevision: row.Revision, DeclaredBy: row.Spec.Lane, DeclaredAt: at,
			Outcome: "complete", Blocker: "none", Availability: "available", EvidenceRefs: []string{"example"},
		}
		return row
	}
	imported := current
	imported.Rows = []control.AssignmentRow{handoff(current.Rows[0], start)}
	imported.RecordedAt = start.Add(70 * time.Minute)
	imported.Revision = 3
	ack := imported
	ack.Rows = []control.AssignmentRow{imported.Rows[0]}
	ack.Rows[0].Acknowledged = 1
	ack.RecordedAt = imported.RecordedAt.Add(time.Minute)
	ack.Revision = 4
	r.Revisions = append(r.Revisions, imported, ack)
	t.Run("exact start and later acknowledgement", func(t *testing.T) {
		x := runPinnedLaneWork(t, r, exitOK)
		if x.Version != 1 || len(x.Attempts) != 3 || !x.Attempts[0].Started.Equal(start) || x.Attempts[2].Outcome != "unknown" {
			t.Fatal("acknowledgement changed attempt evidence")
		}
	})
	t.Run("later import resets acknowledgement", func(t *testing.T) {
		next := imported
		next.Rows = []control.AssignmentRow{imported.Rows[0]}
		next.Revision = 5
		next.RecordedAt = ack.RecordedAt.Add(time.Minute)
		next.Rows[0].HandoffRevision = 2
		fresh := r
		fresh.Revisions = append(r.Revisions, next)
		runPinnedLaneWork(t, fresh, exitOK)
		fresh.Revisions[4].Rows[0].Acknowledged = 2
		runPinnedLaneWork(t, fresh, exitFailed)
	})
	t.Run("separate imports for different assignments", func(t *testing.T) {
		other := current.Rows[0]
		other.Spec.ID, other.Spec.Lane, other.Revision = "other", "thr_example_other", 1
		fresh := r
		fresh.Revisions = append([]control.AssignmentRevision(nil), r.Revisions...)
		for i := 1; i <= 3; i++ {
			rev := &fresh.Revisions[i]
			rev.Rows = []control.AssignmentRow{rev.Rows[0], other}
		}
		next := fresh.Revisions[3]
		next.Revision++
		next.Rows = []control.AssignmentRow{next.Rows[0], handoff(other, start)}
		fresh.Revisions = append(fresh.Revisions, next)
		runPinnedLaneWork(t, fresh, exitOK)
		fresh.Revisions[2].Rows[1] = next.Rows[1]
		fresh.Revisions[3].Rows[1] = next.Rows[1]
		runPinnedLaneWork(t, fresh, exitFailed)
	})
	for name, change := range map[string]func([]control.AssignmentRevision){
		"start before revision":          func(v []control.AssignmentRevision) { v[1].RecordedAt = start.Add(time.Nanosecond) },
		"entire attempt before revision": func(v []control.AssignmentRevision) { v[1].RecordedAt = start.Add(30 * time.Minute) },
		"new row with import": func(v []control.AssignmentRevision) {
			v[0].Rows = []control.AssignmentRow{handoff(first.Rows[0], first.RecordedAt)}
		},
		"missing handoff history": func(v []control.AssignmentRevision) {
			v[0].Rows = []control.AssignmentRow{handoff(first.Rows[0], first.RecordedAt)}
			v[0].Rows[0].HandoffRevision, v[0].Rows[0].Acknowledged = 19, 19
		},
		"same spec bumped": func(v []control.AssignmentRevision) {
			v[0].Rows = []control.AssignmentRow{current.Rows[0]}
			v[0].Rows[0].Revision = 1
			v[0].Inventory.Lanes = current.Inventory.Lanes
		},
		"simultaneous handoff and acknowledgement": func(v []control.AssignmentRevision) { v[2].Rows = ack.Rows },
		"import changes inventory":                 func(v []control.AssignmentRevision) { v[2].Inventory.ObservedAt = start },
		"acknowledgement changes inventory":        func(v []control.AssignmentRevision) { v[3].Inventory.ObservedAt = start },
	} {
		t.Run(name, func(t *testing.T) {
			fresh := r
			fresh.Revisions = append([]control.AssignmentRevision(nil), r.Revisions...)
			change(fresh.Revisions)
			runPinnedLaneWork(t, fresh, exitFailed)
		})
	}
}

func TestUsageOverheadExportTimePrecision(t *testing.T) {
	capture, bindings := laneWorkFile(t, "capture"), laneWorkFile(t, "bindings")
	for _, tc := range []struct{ name, old, replacement string }{
		{"subnanosecond overlap", "09:04:00Z", "09:04:00.0000000009Z"},
		{"invalid offset", "09:04:00Z", "10:04:00+00:60"},
		{"invalid hour", "09:04:00Z", "9:04:00Z"},
		{"decimal comma", "09:03:00Z", "09:03:00,1Z"},
		{"UTC overflow", "2026-01-05T10:00:00Z", "9999-12-31T23:59:59-01:00"},
		{"UTC underflow", "2026-01-05T09:00:00Z", "0000-01-01T00:00:00+01:00"},
		{"period precision", "10:00:00Z", "10:00:00.0000000001Z"},
		{"attempt start precision", "09:01:00Z", "09:01:00.0000000001Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bytes.Replace(bindings, []byte(tc.old), []byte(tc.replacement), 1)
			if bytes.Equal(b, bindings) {
				t.Fatal("fixture edit failed")
			}
			runLaneWorkExport(t, capture, b, exitFailed)
		})
	}
	b := bytes.Replace(bindings, []byte("09:04:00Z"), []byte("10:04:00.000000001+01:00"), 1)
	runLaneWorkExport(t, capture, b, exitFailed)
	b = bytes.Replace(b, []byte("09:04:00Z"), []byte("09:04:00.000000001Z"), 1)
	b = bytes.Replace(b, []byte("2026-01-05T10:00:00Z"), []byte("9999-12-31T22:59:59.999999999-01:00"), 1)
	raw := runLaneWorkExport(t, capture, b, exitOK)
	x := parseLaneWorkExport(raw)
	if len(x.Attempts) != 3 || !x.Attempts[0].Ended.Equal(x.Attempts[2].Started) || x.Attempts[0].Ended.Nanosecond() != 1 {
		t.Fatal("nanosecond boundary lost")
	}
	path := filepath.Join(t.TempDir(), "boundary.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r := laneWorkReport(t, "--evidence", path).Report
	if r == nil || r.Status != "attributed" || r.To == nil || r.To.Format(time.RFC3339Nano) != "9999-12-31T23:59:59.999999999Z" {
		t.Fatal("UTC report lost the last representable instant")
	}
}
