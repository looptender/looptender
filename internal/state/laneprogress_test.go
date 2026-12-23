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
	if _, gone := lp.Gone["k1"]; e.Counted() || !gone {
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
		Latest: &ProgressEvidence{Kind: decide.LaneStarted, At: lt0}, Counted: &ProgressEvidence{Kind: decide.LaneStarted, At: lt0}, Extensions: 2, ExtendedAt: lt0, GitChangedAt: lt0.Add(-time.Hour)}
	now := lt0.Add(time.Hour)
	lp, e, err := ObserveLanes(t.TempDir(), prev, false, "id-b", map[string]string{"k1": "idle", "k2": "active", "k3": "active"}, now, false)
	if err != nil || e.Counted() || lp.Latest != nil || !lp.Since.Equal(now) || lp.Identity != "id-b" {
		t.Fatalf("baseline granted evidence: %+v %+v %v", lp, e, err)
	}
	if lp.Extensions != 2 || lp.Counted == nil || !lp.ExtendedAt.Equal(lt0) || LaneExtensionsUsed(&lp) != 2 {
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
	if err := saveLaneProgress(dir, lanes); err != nil {
		t.Fatal(err)
	}
	now := lt0.Add(time.Hour)
	for i := 1; i <= 2; i++ {
		e := ProgressEvidence{Kind: decide.LaneFinished, At: now.Add(-time.Minute)}
		var ok bool
		var err error
		p, lanes, ok, err = ExtendProgressForLanes(dir, p, lanes, e, time.Hour, 2, now, false)
		if err != nil || !ok || lanes.Extensions != i || !p.ChangedAt.Equal(e.At) || !lanes.GitChangedAt.Equal(lt0) {
			t.Fatalf("extension %d: %+v %+v %t %v", i, p, lanes, ok, err)
		}
		if got := GitProgressTime(p, &lanes); !got.Equal(lt0) {
			t.Fatalf("Git-only time moved with the extension: %v", got)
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
	if err := NoteGitProgress(dir, now, false); err != nil {
		t.Fatal(err)
	}
	loaded, _ := LoadLaneProgress(dir)
	if LaneExtensionsUsed(loaded) != 0 || loaded.Extensions != 2 {
		t.Fatalf("a Git change did not renew the extensions: %+v", loaded)
	}
	moved := p
	moved.ChangedAt = now
	if got := GitProgressTime(moved, loaded); !got.Equal(now) {
		t.Fatalf("Git-only time after a Git change: %v", got)
	}
	p2, l2, ok, err := ExtendProgressForLanes(dir, Progress{Version: 1, Sources: "s", Fingerprint: "f2", ChangedAt: now, ObservedAt: now.Add(time.Hour)}, *loaded, ProgressEvidence{Kind: decide.LaneStarted, At: now.Add(50 * time.Minute)}, time.Hour, 2, now.Add(time.Hour), false)
	if err != nil || !ok || l2.Extensions != 1 || !l2.GitChangedAt.Equal(now) || !GitProgressTime(p2, &l2).Equal(now) {
		t.Fatalf("renewed chain: %+v %+v %t %v", p2, l2, ok, err)
	}
	dry := t.TempDir()
	if _, _, ok, err := ExtendProgressForLanes(dry, moved, *loaded, ProgressEvidence{Kind: decide.LaneFinished, At: now.Add(-time.Minute)}, time.Hour, 2, now.Add(30*time.Minute), true); ok || err != nil {
		t.Fatalf("dry run, not due: %t %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dry, ProgressName)); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote the progress ledger")
	}
}

func TestExtendProgressWritesTheLaneRecordFirst(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, LaneProgressName), 0700); err != nil {
		t.Fatal(err)
	}
	p := Progress{Version: 1, Sources: "s", Fingerprint: "f1", ChangedAt: lt0, ObservedAt: lt0.Add(time.Hour)}
	lanes := LaneProgress{Version: 1, Identity: "id-a", Since: lt0, ObservedAt: lt0.Add(time.Hour)}
	if _, _, ok, err := ExtendProgressForLanes(dir, p, lanes, ProgressEvidence{Kind: decide.LaneFinished, At: lt0.Add(50 * time.Minute)}, time.Hour, 3, lt0.Add(time.Hour), false); ok || err == nil {
		t.Fatalf("an unwritable lane record extended: %t %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ProgressName)); !os.IsNotExist(err) {
		t.Fatal("progress.json was extended without the extension being counted")
	}
}

func TestObserveLanesKeepsThePreviousRecordWhenTheListCannotFit(t *testing.T) {
	dir := t.TempDir()
	prev := &LaneProgress{Version: 1, Identity: "id-a", Since: lt0, ObservedAt: lt0, Children: map[string]string{"k1": "idle"}, Gone: map[string]time.Time{"k0": lt0}}
	over := map[string]string{}
	for i := 0; i <= decide.MaxLaneRoster; i++ {
		over[string(rune('a'+i%26))+time.Duration(i).String()] = "active"
	}
	got, e, err := ObserveLanes(dir, prev, true, "id-a", over, lt0.Add(time.Minute), false)
	if err != nil || e.Counted() || got.Gone["k0"].IsZero() || len(got.Children) != 1 {
		t.Fatalf("%+v %+v %v", got, e, err)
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

func TestProgressHoldsDoNotRenewLaneExtensions(t *testing.T) {
	dir := t.TempDir()
	now := lt0.Add(3 * time.Hour)
	p := Progress{Version: 1, Sources: "s", Fingerprint: "f", ChangedAt: lt0, ObservedAt: now, Held: 2 * time.Hour}
	lanes := LaneProgress{Version: 1, Identity: "id-a", Since: lt0, ObservedAt: now}
	e := ProgressEvidence{Kind: decide.LaneFinished, At: now.Add(-5 * time.Minute)}
	if _, _, ok, err := ExtendProgressForLanes(dir, p, lanes, e, time.Hour, 1, now.Add(-time.Second), true); err != nil || ok {
		t.Fatalf("early extension: %t %v", ok, err)
	}
	_, lanes, ok, err := ExtendProgressForLanes(dir, p, lanes, e, time.Hour, 1, now, false)
	if err != nil || !ok || LaneExtensionsUsed(&lanes) != 1 {
		t.Fatalf("extension at timeout: %+v %t %v", lanes, ok, err)
	}
	saved, err := LoadProgress(dir)
	if err != nil || saved == nil || saved.Held != 0 || !saved.ChangedAt.Equal(e.At) || !GitProgressTime(*saved, &lanes).Equal(lt0) {
		t.Fatalf("wrong baseline after extension: %+v %v", saved, err)
	}
	saved.Held = time.Hour
	saved.ObservedAt = now.Add(2 * time.Hour)
	e.At = saved.ObservedAt
	if _, _, ok, err := ExtendProgressForLanes(dir, *saved, lanes, e, time.Hour, 1, saved.ObservedAt, false); err != nil || ok {
		t.Fatalf("hold renewed spent extension: %t %v", ok, err)
	}
}

func TestLaneExtensionExcludesHoldsAfterActivity(t *testing.T) {
	for _, tt := range []struct {
		name                       string
		held, after, activity, now int
		wantDue                    int
	}{
		{"long hold after activity", 60, 60, 30, 120, 150},
		{"short hold after activity", 10, 10, 50, 70, 120},
		{"hold before activity", 60, 0, 110, 120, 170},
		{"holds on both sides", 60, 20, 80, 120, 160},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(m int) time.Time { return lt0.Add(time.Duration(m) * time.Minute) }
			p := Progress{Version: 1, Sources: "s", Fingerprint: "f", ChangedAt: lt0, ObservedAt: at(tt.now), Held: time.Duration(tt.held) * time.Minute}
			lanes := LaneProgress{Version: 1, Identity: "id-a", Since: lt0, ObservedAt: at(tt.now)}
			e := ProgressEvidence{Kind: decide.LaneFinished, At: at(tt.activity), Held: time.Duration(tt.after) * time.Minute}
			next, _, ok, err := ExtendProgressForLanes(t.TempDir(), p, lanes, e, time.Hour, 3, at(tt.now), true)
			if err != nil || !ok || !next.ChangedAt.Equal(e.At) || !next.TimeoutStart().Add(time.Hour).Equal(at(tt.wantDue)) {
				t.Fatalf("extension: %+v %t %v", next, ok, err)
			}
		})
	}
}
