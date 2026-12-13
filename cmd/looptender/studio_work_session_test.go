package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/nativelane"
)

func TestStudioLaneDocShowsTheSessionLocallyAndTheTranscriptState(t *testing.T) {
	h, sess, key, laneID, stateDir := setupStudioWorkTestPanel(t, true)
	settled := dockNow.Add(-5 * time.Minute)
	lanes := []nativelane.Lane{
		{ID: laneID, Loop: "example-loop", Route: "acp-a", Adapter: "acp", Backend: nativelane.BackendHeadless, Worktree: "/private/example/wt",
			SpawnedAt: dockNow.Add(-15 * time.Minute), State: nativelane.Running},
		{ID: "docs-page", Loop: "example-loop", Route: "claude-b", Adapter: "claude", Backend: nativelane.BackendHeadless, Worktree: "/private/example/wt-docs",
			SpawnedAt: dockNow.Add(-time.Hour), State: nativelane.Settled, Outcome: "complete", SettledAt: &settled,
			SessionID: "00000000-0000-4000-8000-00000000000a", SessionHome: nativelane.SessionHomeRoute},
	}
	b, _ := json.Marshal(nativelane.File{Version: nativelane.VersionWithProvider, Enabled: true, MaxActive: 2, MaxPerDay: 6, Lanes: lanes})
	if err := os.WriteFile(filepath.Join(nativelane.Dir(stateDir), "lanes.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nativelane.LaneDir(stateDir, "docs-page"), 0o700); err != nil {
		t.Fatal(err)
	}
	get := func(lane, query string) studioLaneDoc {
		t.Helper()
		w := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+lane+query, nil)
		var doc studioLaneDoc
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &doc) != nil {
			t.Fatalf("lane %s%s: %d %s", lane, query, w.Code, w.Body.String())
		}
		return doc
	}

	local := get("docs-page", "?identifiers=1")
	if local.Lane.SessionID != "00000000-0000-4000-8000-00000000000a" || local.Lane.SessionHome != "route" || local.Lane.Resume == nil ||
		local.Lane.Resume.Command != "cd '/private/example/wt-docs' && claude --resume 00000000-0000-4000-8000-00000000000a" ||
		!strings.Contains(local.Lane.Resume.Note, "CLAUDE_CONFIG_DIR") {
		t.Errorf("local lane with identifiers: %+v", local.Lane)
	}
	if local.Transcript.State != "missing" || local.Transcript.File != "events.jsonl" {
		t.Errorf("no transcript: %+v", local.Transcript)
	}
	if d := get("docs-page", ""); d.Lane.SessionID != "" || d.Lane.Resume != nil || d.Lane.SessionHome != "" {
		t.Errorf("without identifiers: %+v", d.Lane)
	}
	if d := get(laneID, "?identifiers=1"); d.Transcript.State != "available" || d.Lane.Resume != nil {
		t.Errorf("a running lane with a transcript: %+v %+v", d.Lane, d.Transcript)
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v2/work/"+key+"/lanes/docs-page?identifiers=1", nil)
	w := httptest.NewRecorder()
	if !h.studio.serveWork(w, req, nil, "", "api/v2/work/"+key+"/lanes/docs-page", true) || w.Code != http.StatusOK {
		t.Fatalf("remote: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{"00000000-0000-4000-8000-00000000000a", "sessionHome", "resume", "/private"} {
		if strings.Contains(w.Body.String(), bad) {
			t.Errorf("remote lane document carries %q: %s", bad, w.Body.String())
		}
	}

	raw, err := studioBackend{api: h.studio}.WorkLane(t.Context(), key, "docs-page")
	if err != nil || !strings.Contains(string(raw), `"sessionId":"00000000-0000-4000-8000-00000000000a"`) || !strings.Contains(string(raw), `"transcript":{"state":"missing"`) {
		t.Errorf("Studio's own backend: %v %s", err, raw)
	}
}
