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

func TestStudioSnapshotListsALoopNearItsWakeLimitToReview(t *testing.T) {
	near := wakeLimitLoop("l000000000001", "example-docs", 186, 200)
	near.Naming = &loopNaming{DisplayName: "Example docs", NameSource: "display_name"}
	s := buildStudioSnapshot(dockReport{ReadAt: dockNow, Complete: true, Loops: []dockLoop{near, wakeLimitLoop("l000000000002", "example-api", 141, 200)}}, "v0.5.0")
	want := studioReview{Key: "l000000000001", Loop: "example-docs", Kind: "wake_limit", Reason: "It is close to its wake limit (186/200).", ThresholdPercent: 90}
	if len(s.ToReview) != 1 || s.ToReview[0] != want {
		t.Fatalf("to review %+v, want only %+v", s.ToReview, want)
	}
	if len(s.NeedsYou) != 0 || s.Summary.NeedsYou != 0 || s.Loops[0].NeedsYou || s.Loops[0].State != "supervising" || s.Summary.Working != 2 {
		t.Errorf("a loop near its limit needs nobody: %+v, %+v, %+v", s.NeedsYou, s.Summary, s.Loops[0])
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
		if got := len(s.ToReview) == 1; got != c.want {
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
	if len(s.ToReview) != 0 {
		t.Errorf("an unknown count, an inactive, an archived or an unbounded loop is listed: %+v", s.ToReview)
	}
	body, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "toReview") {
		t.Error("an empty list is not left out")
	}
}

func TestPinnedStudioReadsLoopsToReviewFromCore(t *testing.T) {
	since := dockNow.Add(-time.Hour)
	held := wakeLimitLoop("l000000000002", "example-api", 195, 200)
	held.State, held.Phrase, held.Can = "waiting_for_you", "Waiting for you", []string{"resume", "stop"}
	r := dockReport{ReadAt: dockNow, Complete: true, Identifiers: true,
		NeedsYou: []dockNeed{{Key: held.Key, Loop: held.Name, Kind: "held", Waiting: "asked", By: "owner_thread", Reason: "Its own thread asked for a person.", Note: "Which example page comes first?", Since: &since}},
		Loops:    []dockLoop{wakeLimitLoop("l000000000001", "example-docs", 186, 200), held}}
	served := buildStudioSnapshot(r, "v0.5.0")
	if len(served.ToReview) != 2 || len(served.NeedsYou) != 1 || served.Summary.NeedsYou != 1 {
		t.Fatalf("to review %+v, needs %+v, summary %d", served.ToReview, served.NeedsYou, served.Summary.NeedsYou)
	}
	before := served
	before.ToReview = nil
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
	for _, path := range []string{"/work", "/work?filter=needs", "/work?loop=" + held.Key} {
		if page(served, path) != page(before, path) {
			t.Errorf("%s: a loop near its wake limit changes a page that lists what needs a person", path)
		}
	}
	const heading = `<h2 id="h-review">To review <span class="count-badge">2</span></h2>`
	const needsLink = `data-needs-link>Needs you <b>1</b>`
	for _, path := range []string{"/", "/?loop=" + held.Key} {
		without := page(before, path)
		for _, gone := range []string{"h-review", "near wake limit", "close to its wake limit"} {
			if strings.Contains(without, gone) {
				t.Errorf("%s: Studio works %q out itself when the core sends no toReview", path, gone)
			}
		}
		body := page(served, path)
		for _, once := range []string{heading, needsLink,
			`<p class="reason">It is close to its wake limit (186/200).</p>`, `<p class="reason">It is close to its wake limit (195/200).</p>`,
			`<a class="btn" href="?loop=l000000000001" data-nav>Review…</a>`, `<a class="btn" href="?loop=l000000000002" data-nav>Review…</a>`} {
			if got := strings.Count(body, once); got != 1 {
				t.Errorf("%s shows %q %d times, want once", path, once, got)
			}
		}
		if got := strings.Count(body, `<span class="chip">near wake limit</span>`); got != 2 {
			t.Errorf("%s: %d items are marked near their wake limit, want 2", path, got)
		}
		if !strings.Contains(without, needsLink) {
			t.Errorf("%s: the held loop is not counted without toReview", path)
		}
	}
}

func TestCloudPayloadIsUnchangedByToReview(t *testing.T) {
	r := dockReport{ReadAt: dockNow, Complete: true, Loops: []dockLoop{wakeLimitLoop("l000000000001", "example-docs", 186, 200)}}
	raw, err := cloudSnapshotJSON(r)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["toReview"] == nil {
		t.Fatal("the snapshot has no toReview, so this test compares nothing")
	}
	delete(fields, "toReview")
	without, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []cloud.Masking{cloud.MaskCounts, cloud.MaskOrdinal, cloud.MaskNames} {
		push := func(raw []byte) (cloud.Payload, string) {
			t.Helper()
			var snap cloud.Snapshot
			if err := json.Unmarshal(raw, &snap); err != nil {
				t.Fatal(err)
			}
			p, err := cloud.Build(snap, cloud.Device{ID: "00000000-0000-4000-8000-000000000001", OS: "darwin", LoopSecret: []byte(strings.Repeat("k", 32))}, m, dockNow)
			if err != nil {
				t.Fatal(err)
			}
			body, err := cloud.Encode(p)
			if err != nil {
				t.Fatal(err)
			}
			return p, string(body)
		}
		p, with := push(raw)
		if _, plain := push(without); with != plain {
			t.Errorf("masking %s: the payload changes with toReview:\n%s\n%s", m, with, plain)
		}
		if p.Summary.NeedsYou != 0 {
			t.Errorf("masking %s: the online count includes a loop near its limit: %+v", m, p.Summary)
		}
		for _, l := range p.Loops {
			if l.NeedsYou || l.Hold != nil {
				t.Errorf("masking %s: a loop near its limit is sent as held: %+v", m, l)
			}
		}
	}
}
