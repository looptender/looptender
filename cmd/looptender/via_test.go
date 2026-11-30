//go:build unix

package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
)

// A move asked for through the BB plugin is recorded as such in the control
// history, on both saves, and the timeline says it was not a verified
// person. A move from a terminal records no origin.
func TestTransferViaBBPluginIsRecordedAsSuch(t *testing.T) {
	for _, tc := range []struct{ via, op, text string }{
		{"", "transfer_finish", ""},
		{viaBBPluginForm, "bb_plugin_form_transfer_finish", "with its app form's marker"},
		{viaBBPlugin, "bb_plugin_transfer_finish", "without its app form's marker"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			path, dir := transferApplyFixture(t)
			args := []string{"apply", "--from", "thr_source", "--thread", "thr_destination"}
			if tc.via != "" {
				args = append(args, "--via", tc.via)
			}
			if code, out := callTransferApply(t, path, nil, args...); code != exitOK {
				t.Fatal(code, out)
			}
			j, err := incident.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			var ops []string
			var text string
			for _, r := range j.Records {
				if c := r.ControlChange; c != nil && isTransferOperation(c.Operation) {
					ops = append(ops, c.Operation)
					if !containsString(timelineKinds(r), "ownership") {
						t.Errorf("%s is not an ownership entry", c.Operation)
					}
					text = describeIncident(r)
				}
			}
			begin := strings.Replace(tc.op, "finish", "begin", 1)
			if len(ops) != 2 || ops[0] != begin || ops[1] != tc.op {
				t.Fatalf("operations: %v", ops)
			}
			if tc.text == "" && strings.Contains(text, "BB plugin") || tc.text != "" && (!strings.Contains(text, tc.text) || !strings.Contains(text, "not a verified person")) {
				t.Fatalf("timeline: %s", text)
			}
		})
	}
}

func TestTransferViaRefusesAnUnknownValue(t *testing.T) {
	path, dir := transferApplyFixture(t)
	before, _ := control.Load(dir)
	if code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination", "--via", "person"); code != exitUsage {
		t.Fatal(code, out)
	}
	if after, _ := control.Load(dir); after.PendingTransfer != nil || after.UpdatedAt != before.UpdatedAt {
		t.Fatal("a refused --via changed the control record")
	}
}

// A succession asked for through the BB plugin is recorded as made through
// it, never as a person's. With the app form's marker it archives the held
// predecessor as a person's declaration would, and status says how it was
// asked for; without it, it is no authority and is cancelled.
func TestSuccessionViaBBPluginIsRecordedAsSuch(t *testing.T) {
	for _, tc := range []struct {
		via, by  string
		archived bool
	}{
		{viaBBPluginForm, successionByBBPluginForm, true},
		{viaBBPlugin, successionByBBPlugin, false},
	} {
		t.Run(tc.via, func(t *testing.T) {
			f, _, oldCfg, newCfg := successionWorld(t)
			t.Setenv("BB_THREAD_ID", "")
			s, err := declareSuccession(oldCfg, newCfg, "declared", tc.via, time.Now())
			if err != nil || s.By != tc.by {
				t.Fatalf("declared by %q: %v", s.By, err)
			}
			_, text, _ := f.run("status")
			if !strings.Contains(text, "declared asked through the BB plugin") || !strings.Contains(text, "not a verified person") {
				t.Fatalf("status: %s", text)
			}
			_, js, _ := f.run("status", "--json")
			var st struct {
				ContinuedFrom *continuedFromView `json:"continuedFrom"`
			}
			if json.Unmarshal([]byte(js), &st) != nil || st.ContinuedFrom == nil || st.ContinuedFrom.Via != tc.by {
				t.Fatalf("status --json: %s", js)
			}
			f.tick()
			a, _ := control.LoadArchive(oldCfg.Loop.StateDir)
			if (a != nil) != tc.archived {
				t.Fatalf("archived %v, want %v", a != nil, tc.archived)
			}
			got, _ := control.LoadSuccession(newCfg.Loop.StateDir)
			if !tc.archived && (got == nil || got.CancelledAt == nil || !strings.Contains(got.Cancelled, "a person")) {
				t.Fatalf("not cancelled: %+v", got)
			}
		})
	}
}

func TestInitSucceedsViaNeedsSucceedsAndAKnownValue(t *testing.T) {
	for _, args := range [][]string{
		{"init", "--non-interactive", "--succeeds-via", viaBBPluginForm},
		{"init", "--non-interactive", "--succeeds", "/nonexistent/looptender.yaml", "--succeeds-via", "person"},
		{"init", "--non-interactive", "--succeeds", "/nonexistent/looptender.yaml", "--succeeds-via", ""},
	} {
		if code, _, errs := runWith(args...); code != exitUsage || !strings.Contains(errs, "--succeeds-via") {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
}
