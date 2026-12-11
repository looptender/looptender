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
