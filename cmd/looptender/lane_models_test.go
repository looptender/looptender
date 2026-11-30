//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

// Through the built command against the BB stand-in: a loop with three
// direct lanes, one from a BB that reports no model. A check records what
// each was started with and status counts them, in text and JSON. The lanes'
// titles and their first messages are in what BB returns and are in no
// record and no output. A loop with no lanes shows nothing, and what a check
// decides is the same with and without lanes on record.
func TestStatusCountsLanesByModel(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	if code, out, _ := f.run("status", "--now", "2026-11-16T11:59:00Z"); code != exitOK || strings.Contains(out, "lanes by model") {
		t.Fatalf("status before any lane: %s", out)
	}
	lanes := []struct{ id, provider, execution string }{
		{"thr_lane_a", "example-provider", `"execution":{"model":"example-model-large","reasoningLevel":"medium"},`},
		{"thr_lane_b", "example-provider", `"execution":{"model":"example-model-large","reasoningLevel":"medium"},`},
		{"thr_lane_c", "other-provider", ``}, // a BB that reports no model
	}
	var list []string
	for _, l := range lanes {
		list = append(list, fmt.Sprintf(`{"id":%q}`, l.id))
		write(t, filepath.Join(f.bbDir, l.id+".show"), fmt.Sprintf(`{"thread":{"id":%q,"parentThreadId":"thr_primary","status":"idle","title":"Fictional private lane title","providerId":%q}}`, l.id, l.provider), 0o600)
		write(t, filepath.Join(f.bbDir, l.id+".log"), `[{"seq":1,"type":"client/turn/requested","data":{`+l.execution+`"input":"Fictional private lane brief"}}]`, 0o600)
	}
	write(t, filepath.Join(f.bbDir, "thr_primary.children"), "["+strings.Join(list, ",")+"]", 0o600)
	// Off by default: no lane's log is read, nothing is recorded or shown.
	if r := f.tickAt("2026-11-16T11:55:00Z"); r["action"] != "wake" || r["reason"] != "idle" {
		t.Fatalf("check with the key off: %v", r)
	}
	cfg, _ := config.Load(f.cfg)
	if _, err := os.Stat(filepath.Join(cfg.Loop.StateDir, state.LaneModelsName)); err == nil || strings.Contains(f.read("calls"), "thread log thr_lane_") {
		t.Fatalf("a lane was read or recorded with the key off:\n%s", f.read("calls"))
	}
	if code, out, _ := f.run("status", "--now", "2026-11-16T11:56:00Z"); code != exitOK || strings.Contains(out, "lanes by model") {
		t.Fatalf("status with the key off: %s", out)
	}
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	withKey := strings.Replace(string(raw), "bb: {thread: thr_primary, cli: ", "bb: {thread: thr_primary, children: {record_models: true}, cli: ", 1)
	if withKey == string(raw) {
		t.Fatal("fixture configuration changed shape")
	}
	write(t, f.cfg, withKey, 0o600)
	if code, _, errs := f.run("validate"); code != exitOK {
		t.Fatal(errs)
	}
	if r := f.tickAt("2026-11-16T12:00:00Z"); r["action"] != "wake" || r["reason"] != "idle" {
		t.Fatalf("check: %v", r)
	}
	code, out, errs := f.run("status", "--json", "--now", "2026-11-16T12:01:00Z")
	var status statusOut
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK {
		t.Fatalf("status: %d %s %s", code, out, errs)
	}
	s := status.LaneModels
	if s == nil || s.Availability != "recorded" || *s.Lanes != 3 || *s.NotReported != 1 || len(s.ByModel) != 2 ||
		s.ByModel[0] != (laneModelCount{"example-provider", "example-model-large", "medium", 2}) ||
		s.ByModel[1] != (laneModelCount{"other-provider", "", "", 1}) {
		t.Fatalf("laneModels: %+v", s)
	}
	line := "lanes by model: 3 direct lane(s) on record at the check of 2026-11-16T12:00:00Z: 2 on example-provider, model example-model-large, effort medium; " +
		"1 on other-provider, model and effort not reported (from each lane's first turn request, as BB reported it; a later change of model or effort is not seen)\n"
	code, text, _ := f.run("status", "--now", "2026-11-16T12:01:00Z")
	if code != exitOK || !strings.Contains(text, line) {
		t.Fatalf("status text: %s", text)
	}
	record, err := os.ReadFile(filepath.Join(cfg.Loop.StateDir, state.LaneModelsName))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"Fictional private", "thr_lane_"} {
		if strings.Contains(string(record), private) || strings.Contains(out, private) || strings.Contains(text, private) {
			t.Fatalf("%q in the record or in status", private)
		}
	}
	// Each lane was read once, with one bounded log read from its start.
	calls := f.read("calls")
	for _, l := range lanes {
		if n := strings.Count(calls, "thread log "+l.id+" --json --limit 8\n"); n != 1 {
			t.Fatalf("%s: %d log reads\n%s", l.id, n, calls)
		}
	}
	// The next check reads no lane again and decides as before.
	if r := f.tickAt("2026-11-16T12:05:00Z"); r["action"] != "wake" {
		t.Fatalf("second check: %v", r)
	}
	if n := strings.Count(f.read("calls"), "thread log thr_lane_"); n != 3 {
		t.Fatalf("lane log reads after the second check: %d", n)
	}
	// A record that cannot be read is said to be unavailable, and left.
	write(t, filepath.Join(cfg.Loop.StateDir, state.LaneModelsName), "{", 0o600)
	f.tickAt("2026-11-16T12:10:00Z")
	if b, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, state.LaneModelsName)); string(b) != "{" {
		t.Fatalf("unreadable record rewritten: %s", b)
	}
	code, out, _ = f.run("status", "--json", "--now", "2026-11-16T12:11:00Z")
	status = statusOut{}
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK || status.LaneModels == nil ||
		status.LaneModels.Availability != "unavailable" || status.LaneModels.Reason != "record_unreadable" || status.LaneModels.Lanes != nil {
		t.Fatalf("unreadable: %d %+v", code, status.LaneModels)
	}
	if code, text, _ := f.run("status", "--now", "2026-11-16T12:11:00Z"); code != exitOK || !strings.Contains(text, "lanes by model: unavailable; the record (lane-models.json) cannot be read") {
		t.Fatalf("unreadable text: %s", text)
	}
}
