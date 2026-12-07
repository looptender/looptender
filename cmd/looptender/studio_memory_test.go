package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexrecall"
)

const studioSharedIDRecord = "# Fictional records\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"shared-id","kind":"lane_obligation","scope":"example/ops","claim":"At each wake, post the fictional ops acknowledgement.","status":"active","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-handoff"},"fireOn":{"wake":true}}` +
	"\n```\n"

func studioNoteStore(t *testing.T) *studioMemoryStore {
	t.Helper()
	files := []cortexrecall.File{
		{Path: "a.b-2.md", Content: []byte("# Dash two\n")},
		{Path: "a.b.md", Content: []byte("# Dotted name\n")},
		{Path: "a/b.md", Content: []byte("# Nested name\n")},
		{Path: "prose.md", Content: []byte("# Prose\n\nTyped records go in a `cortex-record` block.\n")},
		{Path: "records.md", Content: []byte(studioSharedIDRecord)},
		{Path: "shared-id.md", Content: []byte("# Same id as a record\n")},
	}
	return buildStudioMemoryStore(t.TempDir(), files, time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC))
}

func TestStudioNoteIDsNeverCollideOrShadowARecord(t *testing.T) {
	s := studioNoteStore(t)
	want := map[string]string{"a.b-2": "a.b-2.md", "a.b": "a.b.md", "a.b-3": "a/b.md", "prose": "prose.md", "shared-id-2": "shared-id.md"}
	if len(s.notes) != len(want) {
		t.Fatalf("notes: %+v", s.notes)
	}
	for id, file := range want {
		r, err := s.record(id)
		if err != nil || r.Provenance.File != file {
			t.Errorf("%s: %+v %v", id, r.Provenance, err)
		}
	}
	r, err := s.record("shared-id")
	if err != nil || r.Provenance.File != "records.md" || r.Kind != "lane_obligation" {
		t.Errorf("record shadowed by a note: %+v %v", r, err)
	}
	seen := map[string]bool{}
	for _, n := range s.notes {
		if seen[n.id] || s.notePaths[n.path] != s.noteIDs[n.id] {
			t.Errorf("note %s at %s is not indexed consistently", n.id, n.path)
		}
		seen[n.id] = true
	}
}

func TestStudioProseMentioningCortexRecordStaysANote(t *testing.T) {
	s := studioNoteStore(t)
	if len(s.recFiles) != 1 || s.recFiles[0].RelativePath != "records.md" {
		t.Fatalf("record files: %+v", s.recFiles)
	}
	if r, err := s.record("prose"); err != nil || r.Title != "prose" {
		t.Fatalf("prose note: %+v %v", r, err)
	}
}

func TestStudioDueSendsNoFiredAt(t *testing.T) {
	due, err := studioNoteStore(t).due()
	if err != nil || len(due.Items) != 1 || due.Items[0].ID != "shared-id" || due.Items[0].State != "due" {
		t.Fatalf("due: %+v %v", due, err)
	}
	b, _ := json.Marshal(due)
	if strings.Contains(string(b), "firedAt") {
		t.Fatalf("firedAt sent: %s", b)
	}
}
