package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestProgressChangedBySaysWhichEvidenceCounted(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if got := progressChangedBy(dir, t0); got != decide.GitProgressEvidence {
		t.Fatalf("no record: %q", got)
	}
	p := state.Progress{Version: 1, Sources: "s", Fingerprint: "f", ChangedAt: t0, ObservedAt: t0.Add(2 * time.Hour)}
	p, _, err := state.CountLaneProgress(dir, p, nil, state.ProgressEvidence{Kind: decide.LaneFinished, At: t0.Add(time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := progressChangedBy(dir, p.ChangedAt); got != decide.LaneFinished || progressEvidenceWords(got) != "a lane finished a turn" {
		t.Fatalf("lane evidence: %q", got)
	}
	if got := progressChangedBy(dir, p.ChangedAt.Add(time.Minute)); got != decide.GitProgressEvidence {
		t.Fatalf("a later Git change: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, state.LaneProgressName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := progressChangedBy(dir, p.ChangedAt); got != "unknown" || progressEvidenceWords(got) != "unknown evidence" {
		t.Fatalf("unreadable record: %q", got)
	}
}
