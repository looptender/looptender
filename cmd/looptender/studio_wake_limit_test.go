package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/cloud"
)

func wakeLimitLoop(key, name string, used, limit int64) dockLoop {
	return dockLoop{Key: key, Name: name, State: "supervising", Phrase: "Supervising", Can: []string{"pause", "stop"},
		Limits: []dockLimit{{Label: "Messages sent", Used: &used, Max: &limit}}}
}

func wakeLimitNeedsOf(s studioSnapshot) []studioNeed {
	var out []studioNeed
	for _, n := range s.NeedsYou {
		if n.Kind == "wake_limit" {
			out = append(out, n)
		}
	}
	return out
}

func TestStudioSnapshotListsALoopNearItsWakeLimit(t *testing.T) {
	near := wakeLimitLoop("l000000000001", "example-docs", 186, 200)
	near.Naming = &loopNaming{DisplayName: "Example docs", NameSource: "display_name"}
	s := buildStudioSnapshot(dockReport{ReadAt: dockNow, Complete: true, Loops: []dockLoop{near, wakeLimitLoop("l000000000002", "example-api", 141, 200)}}, "v0.5.0")
	needs := wakeLimitNeedsOf(s)
	if len(needs) != 1 || len(s.NeedsYou) != 1 || s.Summary.NeedsYou != 1 {
		t.Fatalf("needs %+v, summary %d, want the one loop near its limit, counted once", s.NeedsYou, s.Summary.NeedsYou)
	}
	n := needs[0]
	if n.Key != "l000000000001" || n.Loop != "example-docs" || n.Reason != "It is close to its wake limit (186/200)." || n.ThresholdPercent != 90 {
		t.Errorf("need %+v", n)
	}
	if n.Actions == nil || len(n.Actions) != 0 || n.Waiting != "" || n.By != "" || n.Since != nil {
		t.Errorf("the item informs only, so it offers no action and claims no wait: %+v", n)
	}
	if s.Loops[0].NeedsYou || s.Loops[0].State != "supervising" || s.Summary.Working != 2 {
		t.Errorf("the loop is not held: %+v, %+v", s.Loops[0], s.Summary)
	}
	body, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "snapshot", body)
}

func TestStudioWakeLimitThreshold(t *testing.T) {
	for _, c := range []struct {
		used, limit int64
		want        bool
	}{{179, 200, false}, {180, 200, true}, {200, 200, true}, {13, 15, false}, {14, 15, true}, {0, 0, false}, {0, 1, false}, {1, 1, true}} {
		s := buildStudioSnapshot(dockReport{ReadAt: dockNow, Loops: []dockLoop{wakeLimitLoop("l000000000001", "example-docs", c.used, c.limit)}}, "")
		if got := len(wakeLimitNeedsOf(s)) == 1; got != c.want {
			t.Errorf("%d of %d: listed %v, want %v", c.used, c.limit, got, c.want)
		}
	}
	unknown := wakeLimitLoop("l000000000001", "example-docs", 199, 200)
	unknown.Limits[0].Used, unknown.Limits[0].Unknown = nil, true
	inactive := wakeLimitLoop("l000000000002", "example-old", 199, 200)
	inactive.Inactive = true
	archived := wakeLimitLoop("l000000000003", "example-gone", 199, 200)
	archived.Archived = &archiveView{}
	unbounded := dockLoop{Key: "l000000000004", Name: "example-api", State: "supervising"}
	s := buildStudioSnapshot(dockReport{ReadAt: dockNow, Loops: []dockLoop{unknown, inactive, archived, unbounded}}, "")
	if len(s.NeedsYou) != 0 || s.Summary.NeedsYou != 0 {
		t.Errorf("an unknown count, an inactive, an archived or an unbounded loop is listed: %+v", s.NeedsYou)
	}
}

func TestPinnedStudioShowsALoopNearItsWakeLimitOnce(t *testing.T) {
	since := dockNow.Add(-time.Hour)
	held := wakeLimitLoop("l000000000002", "example-api", 195, 200)
	held.State, held.Phrase, held.Can = "waiting_for_you", "Waiting for you", []string{"resume", "stop"}
	r := dockReport{ReadAt: dockNow, Complete: true, Identifiers: true,
		NeedsYou: []dockNeed{{Key: held.Key, Loop: held.Name, Kind: "held", Waiting: "asked", By: "owner_thread", Reason: "Its own thread asked for a person.", Note: "Which example page comes first?", Since: &since}},
		Loops:    []dockLoop{wakeLimitLoop("l000000000001", "example-docs", 186, 200), held}}
	served := buildStudioSnapshot(r, "v0.5.0")
	if len(wakeLimitNeedsOf(served)) != 2 || served.Summary.NeedsYou != 3 {
		t.Fatalf("needs %+v, summary %d", served.NeedsYou, served.Summary.NeedsYou)
	}
	before := served
	before.NeedsYou = nil
	for _, n := range served.NeedsYou {
		if n.Kind != "wake_limit" {
			before.NeedsYou = append(before.NeedsYou, n)
		}
	}
	before.Summary.NeedsYou = len(before.NeedsYou)
	info, err := json.Marshal(studioInfo{SchemaVersion: studioSchemaVersion, Build: "v0.5.0", Changes: "all", Person: true})
	if err != nil {
		t.Fatal(err)
	}
	page := func(s studioSnapshot, path string) string {
		t.Helper()
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		studio.New(parityStudioBackend{info: info, snap: raw}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	for _, path := range []string{"/", "/?loop=" + held.Key, "/work", "/work?filter=needs", "/work?loop=" + held.Key} {
		if page(served, path) != page(before, path) {
			t.Errorf("%s: the pinned Studio's page changes when the core serves the item", path)
		}
	}
	overview := page(served, "/")
	for _, reason := range []string{"Example docs is close to its wake limit (186/200).", "Example api is close to its wake limit (195/200)."} {
		if got := strings.Count(overview, reason); got != 1 {
			t.Errorf("Overview shows %q %d times, want once", reason, got)
		}
	}
	if !strings.Contains(overview, `data-needs-link>Needs you <b>1</b>`) {
		t.Error("the pinned Studio's own count is not the one held loop")
	}
}

func TestCloudPayloadDoesNotCallAWakeLimitAHold(t *testing.T) {
	raw, err := cloudSnapshotJSON(dockReport{ReadAt: dockNow, Complete: true, Loops: []dockLoop{wakeLimitLoop("l000000000001", "example-docs", 186, 200)}})
	if err != nil {
		t.Fatal(err)
	}
	var snap cloud.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	p, err := cloud.Build(snap, cloud.Device{ID: "00000000-0000-4000-8000-000000000001", OS: "darwin", LoopSecret: []byte(strings.Repeat("k", 32))}, cloud.MaskOrdinal, dockNow)
	if err != nil {
		t.Fatal(err)
	}
	if p.Summary.NeedsYou != 1 || len(p.Loops) != 1 || p.Loops[0].Hold != nil || p.Loops[0].NeedsYou {
		t.Errorf("payload %+v, want the item counted and no hold on the loop", p)
	}
}
