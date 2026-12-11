package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

var lt0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func TestObserveLanesBaselineThenEvidence(t *testing.T) {
	dir := t.TempDir()
	lp, e, err := ObserveLanes(dir, nil, false, "id-a", map[string]string{"k1": "active"}, lt0, false)
	if err != nil || e.Counted() || lp.Latest != nil || !lp.Since.Equal(lt0) {
		t.Fatalf("baseline counted evidence: %+v %+v %v", lp, e, err)
	}
	loaded, err := LoadLaneProgress(dir)
	if err != nil || loaded == nil || loaded.Children["k1"] != "active" {
		t.Fatalf("load: %+v %v", loaded, err)
	}
	t1 := lt0.Add(5 * time.Minute)
	lp, e, err = ObserveLanes(dir, loaded, true, "id-a", map[string]string{"k1": "idle", "k2": "active"}, t1, false)
	if err != nil || e != (decide.LaneEvidence{Started: 1, Finished: 1}) || lp.Latest == nil || lp.Latest.Kind != decide.LaneFinished || !lp.Since.Equal(lt0) {
		t.Fatalf("evidence: %+v %+v %v", lp, e, err)
	}
	lp, e, _ = ObserveLanes(dir, &lp, true, "id-a", map[string]string{"k2": "active"}, t1.Add(time.Minute), false)
	if e.Counted() || lp.Children["k1"] != decide.LaneGone {
		t.Fatalf("archived lane: %+v %+v", lp, e)
	}
	if _, e, _ = ObserveLanes(dir, &lp, true, "id-a", map[string]string{"k1": "active", "k2": "active"}, t1.Add(2*time.Minute), false); e.Counted() {
		t.Fatal("an unarchived lane counted as started")
	}
	if _, _, err := ObserveLanes(dir, &lp, true, "id-a", map[string]string{}, lt0, false); err == nil {
		t.Fatal("a clock behind the record was accepted")
	}
}

func TestStaleOrOtherTargetRecordIsABaselineThatGrantsNothing(t *testing.T) {
	prev := &LaneProgress{Version: 1, Identity: "id-a", Since: lt0, ObservedAt: lt0, Children: map[string]string{"k1": "active"},
		Latest: &ProgressEvidence{Kind: decide.LaneStarted, At: lt0}, Counted: &ProgressEvidence{Kind: decide.LaneStarted, At: lt0}, Extensions: 2, Sources: "s", Fingerprint: "f"}
	now := lt0.Add(time.Hour)
	lp, e, err := ObserveLanes(t.TempDir(), prev, false, "id-b", map[string]string{"k1": "idle", "k2": "active", "k3": "active"}, now, false)
	if err != nil || e.Counted() || lp.Latest != nil || !lp.Since.Equal(now) || lp.Identity != "id-b" {
		t.Fatalf("baseline granted evidence: %+v %+v %v", lp, e, err)
	}
	if lp.Extensions != 2 || lp.Counted == nil || lp.Sources != "s" || lp.Fingerprint != "f" {
		t.Fatalf("baseline dropped the extension count: %+v", lp)
	}
	if _, ok := lp.Evidence(); ok {
		t.Fatal("a baseline has evidence")
	}
}

func TestLaneRecordFreshness(t *testing.T) {
	held := lt0
	rec := &LaneProgress{Identity: "id-a", ObservedAt: lt0}
	heldRec := &LaneProgress{Identity: "id-a", ObservedAt: lt0, HeldAt: &held}
	f := func(id string, now, progressObserved time.Time) LaneFreshness {
		return LaneFreshness{Identity: id, Now: now, StaleAfter: 15 * time.Minute, ProgressObservedAt: progressObserved}
	}
	for name, c := range map[string]struct {
		rec  *LaneProgress
		f    LaneFreshness
		want bool
	}{
		"no record":                      {nil, f("id-a", lt0, lt0), false},
		"recent, same target":            {rec, f("id-a", lt0.Add(10*time.Minute), lt0), true},
		"another target":                 {rec, f("id-b", lt0.Add(time.Minute), lt0), false},
		"older than the check interval":  {rec, f("id-a", lt0.Add(time.Hour), lt0), false},
		"clock behind":                   {rec, f("id-a", lt0.Add(-time.Minute), lt0), false},
		"taken at the hold, nothing ran": {heldRec, f("id-a", lt0.Add(48*time.Hour), lt0), true},
		"taken at the hold, then checks ran without lanes": {heldRec, f("id-a", lt0.Add(48*time.Hour), lt0.Add(24*time.Hour)), false},
		"held record, another target":                      {heldRec, f("id-b", lt0.Add(48*time.Hour), lt0), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := c.rec.Fresh(c.f); got != c.want {
				t.Fatalf("got %t", got)
			}
		})
	}
}

func TestExtendProgressForLanesIsCappedUntilGitMoves(t *testing.T) {
	dir := t.TempDir()
	p := Progress{Version: 1, Sources: "s", Fingerprint: "f1", ChangedAt: lt0, ObservedAt: lt0.Add(time.Hour)}
	lanes := LaneProgress{Version: 1, Identity: "id-a", Since: lt0, ObservedAt: lt0.Add(time.Hour)}
	now := lt0.Add(time.Hour)
	for i := 1; i <= 2; i++ {
		e := ProgressEvidence{Kind: decide.LaneFinished, At: now.Add(-time.Minute)}
		var ok bool
		var err error
		p, lanes, ok, err = ExtendProgressForLanes(dir, p, lanes, e, time.Hour, 2, now, false)
		if err != nil || !ok || lanes.Extensions != i || !p.ChangedAt.Equal(e.At) {
			t.Fatalf("extension %d: %+v %+v %t %v", i, p, lanes, ok, err)
		}
		now = now.Add(time.Hour)
		p.ObservedAt = now
	}
	if _, _, ok, _ := ExtendProgressForLanes(dir, p, lanes, ProgressEvidence{Kind: decide.LaneFinished, At: now.Add(-time.Minute)}, time.Hour, 2, now, false); ok {
		t.Fatal("extended past the cap")
	}
	saved, _ := LoadProgress(dir)
	if saved == nil || !saved.ChangedAt.Equal(p.ChangedAt) {
		t.Fatalf("progress ledger not saved: %+v", saved)
	}
	moved := p
	moved.Fingerprint = "f2"
	if LaneExtensionsUsed(moved, &lanes) != 0 {
		t.Fatal("a Git change did not renew the extensions")
	}
	edited := p
	edited.Sources, edited.Fingerprint = "s2", "f3"
	if LaneExtensionsUsed(edited, &lanes) != 2 {
		t.Fatal("a repository-list edit renewed the extensions")
	}
	dry := t.TempDir()
	if _, _, ok, err := ExtendProgressForLanes(dry, moved, lanes, ProgressEvidence{Kind: decide.LaneFinished, At: now.Add(-time.Minute)}, time.Hour, 2, now, true); !ok || err != nil {
		t.Fatalf("dry run: %t %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dry, ProgressName)); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote the progress ledger")
	}
}

func TestMarkLaneHoldOnlyForThisChecksRecord(t *testing.T) {
	dir := t.TempDir()
	lp := LaneProgress{Version: 1, Identity: "id-a", Since: lt0, ObservedAt: lt0}
	if got, _ := MarkLaneHold(dir, lp, lt0.Add(time.Minute), false); got.HeldAt != nil {
		t.Fatal("marked an older record")
	}
	got, err := MarkLaneHold(dir, lp, lt0, false)
	if err != nil || got.HeldAt == nil {
		t.Fatalf("%+v %v", got, err)
	}
	loaded, _ := LoadLaneProgress(dir)
	if loaded == nil || loaded.HeldAt == nil || !loaded.HeldAt.Equal(lt0) {
		t.Fatalf("%+v", loaded)
	}
}

func TestLoadLaneProgressRefusesMalformed(t *testing.T) {
	ok := `"identity":"id-a","since":"2026-12-01T09:00:00Z","observedAt":"2026-12-01T09:00:00Z","children":{}`
	for name, body := range map[string]string{
		"version":       `{"version":2,` + ok + `}`,
		"no identity":   `{"version":1,"since":"2026-12-01T09:00:00Z","observedAt":"2026-12-01T09:00:00Z"}`,
		"no observed":   `{"version":1,"identity":"id-a","since":"2026-12-01T09:00:00Z"}`,
		"since later":   `{"version":1,"identity":"id-a","since":"2026-12-02T09:00:00Z","observedAt":"2026-12-01T09:00:00Z"}`,
		"unknown kind":  `{"version":1,` + ok + `,"latest":{"kind":"transcript","at":"2026-12-01T09:00:00Z"}}`,
		"evidence time": `{"version":1,` + ok + `,"counted":{"kind":"lane_started"}}`,
		"negative":      `{"version":1,` + ok + `,"extensions":-1}`,
		"not json":      `{`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, LaneProgressName), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadLaneProgress(dir); err != ErrLaneProgress {
				t.Fatalf("got %v", err)
			}
		})
	}
}
