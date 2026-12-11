package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestProgressChangedBySaysWhichEvidenceCounted(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := state.Progress{Version: 1, Sources: "s", Fingerprint: "f", ChangedAt: t0, ObservedAt: t0.Add(time.Hour)}
	if got, used, known := progressChangedBy(dir, p); got != decide.GitProgressEvidence || used != 0 || !known {
		t.Fatalf("no record: %q %d %t", got, used, known)
	}
	lanes := state.LaneProgress{Version: 1, Identity: "id-a", Since: t0, ObservedAt: t0.Add(time.Hour)}
	p, _, ok, err := state.ExtendProgressForLanes(dir, p, lanes, state.ProgressEvidence{Kind: decide.LaneFinished, At: t0.Add(50 * time.Minute)}, time.Hour, 3, t0.Add(time.Hour), false)
	if err != nil || !ok {
		t.Fatal(err)
	}
	got, used, _ := progressChangedBy(dir, p)
	if got != decide.LaneFinished || used != 1 || progressEvidenceWords(got) != "a lane finished a turn" {
		t.Fatalf("lane evidence: %q %d", got, used)
	}
	if w := laneExtensionsWords(&laneExtensionsStatus{Used: used, Max: 3}); !strings.Contains(w, "1 of 3") {
		t.Fatal(w)
	}
	later := p
	later.ChangedAt = p.ChangedAt.Add(time.Minute)
	if got, _, _ := progressChangedBy(dir, later); got != decide.GitProgressEvidence {
		t.Fatalf("a later Git change: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, state.LaneProgressName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, _, known := progressChangedBy(dir, p); got != "unknown" || known || progressEvidenceWords(got) != "unknown evidence" || laneExtensionsWords(nil) != "lane extensions unknown" {
		t.Fatalf("unreadable record: %q", got)
	}
}

func TestStudioNamesLaneProgressInTheHold(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		allowance *progressAllowanceStatus
		want      string
	}{
		{nil, "No Git progress within its time limit."},
		{&progressAllowanceStatus{Lanes: true, LaneExtensions: &laneExtensionsStatus{Used: 1, Max: 3}}, "No Git or lane progress within its time limit."},
		{&progressAllowanceStatus{Lanes: true, LaneExtensions: &laneExtensionsStatus{Used: 3, Max: 3}}, "No Git progress within its time limit, and its lane extensions are spent."},
	} {
		n := dockHoldNeed(&statusOut{ProgressAllowance: c.allowance}, &dockHold{At: at, Cause: "git_limit"}, false)
		if n == nil || n.Reason != c.want {
			t.Fatalf("%+v: %+v", c.allowance, n)
		}
	}
	if !strings.Contains(dockReason("git_limit"), "lanes") {
		t.Fatal(dockReason("git_limit"))
	}
}

func TestStatusShowsGitProgressApartFromTheLaneExtension(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := state.Progress{Version: 1, Sources: "s", Fingerprint: "f", ChangedAt: t0, ObservedAt: t0.Add(time.Hour)}
	lanes := state.LaneProgress{Version: 1, Identity: "id-a", Since: t0, ObservedAt: t0.Add(time.Hour)}
	p, _, _, err := state.ExtendProgressForLanes(dir, p, lanes, state.ProgressEvidence{Kind: decide.LaneFinished, At: t0.Add(50 * time.Minute)}, time.Hour, 3, t0.Add(time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	by, used, git, known := laneProgressOf(dir, p)
	if !known || used != 1 || !git.Equal(t0) || by != decide.LaneFinished {
		t.Fatalf("%q %d %v %t", by, used, git, known)
	}
	until := p.ChangedAt.Add(time.Hour)
	words := laneProgressWords(&progressAllowanceStatus{ChangedAt: &p.ChangedAt, GitChangedAt: &git, ExtendedUntil: &until, ChangedBy: by})
	for _, want := range []string{"last Git progress 2026-12-01T09:00:00Z", "extended by lane activity until 2026-12-01T10:50:00Z", "a lane finished a turn"} {
		if !strings.Contains(words, want) {
			t.Fatalf("%q lacks %q", words, want)
		}
	}
	if w := laneProgressWords(&progressAllowanceStatus{ChangedAt: &t0, GitChangedAt: &t0}); strings.Contains(w, "extended") {
		t.Fatal(w)
	}
}
