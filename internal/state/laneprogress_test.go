package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestLaneRosterBaselineThenEvidence(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	lp, e, err := ObserveLaneRoster(dir, nil, map[string]string{"k1": "active"}, t0, false)
	if err != nil || e.Counted() || lp.Latest != nil {
		t.Fatalf("baseline counted evidence: %+v %+v %v", lp, e, err)
	}
	loaded, err := LoadLaneProgress(dir)
	if err != nil || loaded == nil || loaded.Children["k1"] != "active" {
		t.Fatalf("load: %+v %v", loaded, err)
	}
	t1 := t0.Add(time.Hour)
	lp, e, err = ObserveLaneRoster(dir, loaded, map[string]string{"k1": "idle", "k2": "active"}, t1, false)
	if err != nil || e != (decide.LaneEvidence{Started: 1, Finished: 1}) || lp.Latest == nil || lp.Latest.Kind != decide.LaneFinished || !lp.Latest.At.Equal(t1) {
		t.Fatalf("evidence: %+v %+v %v", lp, e, err)
	}
	if _, _, err := ObserveLaneRoster(dir, &lp, map[string]string{}, t0, false); err == nil {
		t.Fatal("a clock behind the record was accepted")
	}
}

func TestEmptyRosterIsABaselineButNoRecordIsNot(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := Progress{Version: 1, Sources: "s", Fingerprint: "f", ChangedAt: t0, ObservedAt: t0.Add(2 * time.Hour)}
	_, lanes, err := CountLaneProgress(dir, p, nil, ProgressEvidence{Kind: decide.NativeLaneStarted, At: t0.Add(time.Hour)}, false)
	if err != nil || lanes == nil || lanes.Children != nil {
		t.Fatalf("count: %+v %v", lanes, err)
	}
	loaded, err := LoadLaneProgress(dir)
	if err != nil || loaded.Children != nil {
		t.Fatalf("a record without a roster loaded as a roster baseline: %+v %v", loaded, err)
	}
	_, e, err := ObserveLaneRoster(dir, loaded, map[string]string{"k1": "active"}, t0.Add(3*time.Hour), false)
	if err != nil || e.Counted() {
		t.Fatalf("the first roster counted as evidence: %+v %v", e, err)
	}
	loaded, _ = LoadLaneProgress(dir)
	if loaded.Counted == nil || loaded.Counted.Kind != decide.NativeLaneStarted {
		t.Fatalf("the roster read dropped the counted evidence: %+v", loaded)
	}
	_, e, _ = ObserveLaneRoster(dir, &LaneProgress{Version: 1, Children: map[string]string{}, ObservedAt: t0}, map[string]string{"k1": "active"}, t0.Add(time.Hour), true)
	if !e.Counted() {
		t.Fatal("a lane started under an empty roster baseline was not counted")
	}
}

func TestCountLaneProgressMovesTheTimerForwardOnly(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := Progress{Version: 1, Sources: "s", Fingerprint: "f", ChangedAt: t0.Add(time.Hour), ObservedAt: t0.Add(2 * time.Hour)}
	got, _, err := CountLaneProgress(dir, p, nil, ProgressEvidence{Kind: decide.LaneFinished, At: t0}, false)
	if err != nil || !got.ChangedAt.Equal(p.ChangedAt) {
		t.Fatalf("older evidence moved the timer: %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, LaneProgressName)); !os.IsNotExist(err) {
		t.Fatal("older evidence wrote a record")
	}
	got, lanes, err := CountLaneProgress(dir, p, nil, ProgressEvidence{Kind: decide.LaneFinished, At: t0.Add(5 * time.Hour)}, false)
	if err != nil || !got.ChangedAt.Equal(p.ObservedAt) || lanes.Counted.Kind != decide.LaneFinished {
		t.Fatalf("newer evidence: %+v %+v %v", got, lanes, err)
	}
	saved, err := LoadProgress(dir)
	if err != nil || !saved.ChangedAt.Equal(p.ObservedAt) {
		t.Fatalf("progress ledger not saved: %+v %v", saved, err)
	}
	dry := t.TempDir()
	if _, _, err := CountLaneProgress(dry, p, nil, ProgressEvidence{Kind: decide.LaneFinished, At: t0.Add(90 * time.Minute)}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dry, ProgressName)); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote the progress ledger")
	}
}

func TestLoadLaneProgressRefusesMalformed(t *testing.T) {
	for name, body := range map[string]string{
		"version":       `{"version":2,"children":{},"observedAt":"2026-12-01T09:00:00Z"}`,
		"no observed":   `{"version":1,"children":{}}`,
		"unknown kind":  `{"version":1,"children":{},"observedAt":"2026-12-01T09:00:00Z","latest":{"kind":"transcript","at":"2026-12-01T09:00:00Z"}}`,
		"evidence time": `{"version":1,"children":{},"observedAt":"2026-12-01T09:00:00Z","counted":{"kind":"lane_started"}}`,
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
