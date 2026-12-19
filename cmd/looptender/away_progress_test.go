package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

func TestAwayProgressInSummaryText(t *testing.T) {
	at := time.Date(2026, 12, 14, 14, 2, 0, 0, time.UTC)
	s := away.Summary{ID: "aw-1a2b", Level: away.Routine, Since: at, EndedAt: at.Add(time.Hour)}
	if strings.Contains(awaySummaryText(s), "Progress:") {
		t.Fatalf("summary without progress should not print Progress line:\n%s", awaySummaryText(s))
	}
	bar := away.BuildProgressBar(away.ProgressInput{
		Release:          "v0.6.0",
		StartLabel:       "14:02",
		IsLooptenderRepo: true,
		RunningCommits:   map[string]bool{"abc1234": true},
		Items: []away.ProgressItem{
			{ID: "i1", Label: "Item one", Stage: away.StageVerifiedLive, EvidenceWriter: "alice", WriterKind: away.WriterPerson, Commit: "abc1234"},
			{ID: "i2", Label: "Item two", Stage: away.StageInstalled, MovedWhileAway: true, Commit: "abc1234"},
			{ID: "i3", Label: "Item three", Stage: away.StageTodo},
		},
	})
	s.Progress = &bar
	out := awaySummaryText(s)
	if !strings.Contains(out, "Progress: 2 of 3 v0.6.0 items · +1 since 14:02 (1 verified live, 1 installed, 0 merged, 1 to do)") {
		t.Fatalf("summary missing progress line:\n%s", out)
	}
}

func TestAwayProgressInStatusCLI(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "away")
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	since := now.Add(-time.Hour)

	origDir := awayDir
	origNow := awayNow
	t.Cleanup(func() {
		awayDir = origDir
		awayNow = origNow
	})
	awayDir = func() (string, error) { return dir, nil }
	awayNow = func() time.Time { return now }

	rec := away.Record{
		Version:    away.Version,
		ID:         "aw-2b3c",
		Scope:      []string{"loop:example-loop"},
		Level:      away.Routine,
		Since:      since,
		Until:      now.Add(2 * time.Hour),
		Ceiling:    now.Add(2 * time.Hour),
		By:         away.By{Kind: away.ByPerson, Check: away.CheckSession},
		ChangedAt:  since,
		Generation: 1,
	}
	if _, err := away.Update(dir, func(*away.Record, bool) (away.Change, error) {
		return away.Change{Next: &rec}, nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := away.SaveProgress(dir, away.ProgressRecord{
		AwayID:           rec.ID,
		Release:          "v0.6.0",
		IsLooptenderRepo: false,
		Items: []away.ProgressItem{
			{ID: "pr-10", Label: "Ship feature", Stage: away.StageInstalled, MovedWhileAway: true, Commit: "aaa1111"},
			{ID: "pr-11", Label: "Next item", Stage: away.StageTodo},
		},
	}); err != nil {
		t.Fatalf("SaveProgress: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := awayStatusCommand(env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}, nil)
	if code != exitOK {
		t.Fatalf("away status = %d, stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "progress: 1 of 2 v0.6.0 items · +1") || !strings.Contains(stdout.String(), "0 installed, 1 merged, 1 to do") {
		t.Fatalf("away status text missing downgraded progress:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = awayStatusCommand(env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}, []string{"--json"})
	if code != exitOK {
		t.Fatalf("away status --json = %d, stderr: %s", code, stderr.String())
	}
	var payload struct {
		Active   bool              `json:"active"`
		Progress *away.ProgressBar `json:"progress"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal: %v\n%s", err, stdout.String())
	}
	if !payload.Active || payload.Progress == nil || payload.Progress.Merged != 1 || payload.Progress.Installed != 0 {
		t.Fatalf("status json progress = %+v", payload.Progress)
	}

	other := rec
	other.ID = "aw-9999"
	if got := awayLoadProgressBar(other); got != nil {
		t.Fatalf("mismatched away ID returned progress: %+v", got)
	}
}

func TestStudioAwayProgressEndpointAndMasking(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "away")
	regDir := filepath.Join(tmp, "registry")
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	since := now.Add(-time.Hour)

	origDir := awayDir
	origNow := awayNow
	t.Cleanup(func() {
		awayDir = origDir
		awayNow = origNow
	})
	awayDir = func() (string, error) { return dir, nil }
	awayNow = func() time.Time { return now }

	rec := away.Record{
		Version:    away.Version,
		ID:         "aw-4d5e",
		Scope:      []string{"loop:example-loop"},
		Level:      away.Routine,
		Since:      since,
		Until:      now.Add(2 * time.Hour),
		Ceiling:    now.Add(2 * time.Hour),
		By:         away.By{Kind: away.ByPerson, Check: away.CheckSession},
		ChangedAt:  since,
		Generation: 1,
	}
	if _, err := away.Update(dir, func(*away.Record, bool) (away.Change, error) {
		return away.Change{Next: &rec}, nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	api := &studioAPI{reader: &dockReader{directory: regDir}}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v2/away?identifiers=1", nil)
	api.serveAway(w, req, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET without progress = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"progress"`) {
		t.Fatalf("GET without progress file should omit progress field: %s", w.Body.String())
	}

	if err := away.SaveProgress(dir, away.ProgressRecord{
		AwayID:           rec.ID,
		Release:          "v0.6.0",
		IsLooptenderRepo: true,
		RunningCommits:   []string{"abc1234"},
		Items: []away.ProgressItem{
			{ID: "item-secret", Label: "Private PR title", Stage: away.StageVerifiedLive, MovedWhileAway: true, EvidenceWriter: "lane-verify", WriterKind: away.WriterAgent, Commit: "abc1234"},
			{ID: "item-human", Label: "Human verified", Stage: away.StageVerifiedLive, EvidenceWriter: "alice", WriterKind: away.WriterPerson, Commit: "abc1234"},
		},
	}); err != nil {
		t.Fatalf("SaveProgress: %v", err)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v2/away?identifiers=1", nil)
	api.serveAway(w, req, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET with progress = %d %s", w.Code, w.Body.String())
	}
	var doc studioAwayDoc
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if doc.Progress == nil || doc.Progress.VerifiedLive != 2 || doc.Progress.MovedCount != 1 {
		t.Fatalf("doc.Progress = %+v", doc.Progress)
	}
	if doc.Progress.Items[1].EvidenceWriter != "agent: lane-verify" {
		t.Fatalf("agent writer = %q, want %q", doc.Progress.Items[1].EvidenceWriter, "agent: lane-verify")
	}

	wMasked := httptest.NewRecorder()
	reqMasked := httptest.NewRequest(http.MethodGet, "/api/v2/away", nil)
	api.serveAway(wMasked, reqMasked, nil, "")
	if wMasked.Code != http.StatusOK {
		t.Fatalf("GET masked = %d %s", wMasked.Code, wMasked.Body.String())
	}
	raw := wMasked.Body.String()
	for _, secret := range []string{"item-secret", "Private PR title", "abc1234", "alice", "lane-verify"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("masked /api/v2/away leaked %q: %s", secret, raw)
		}
	}
	var masked studioAwayDoc
	if err := json.Unmarshal(wMasked.Body.Bytes(), &masked); err != nil {
		t.Fatalf("json.Unmarshal masked: %v", err)
	}
	if masked.Progress == nil || masked.Progress.VerifiedLive != 2 {
		t.Fatalf("masked progress counts lost: %+v", masked.Progress)
	}
}
