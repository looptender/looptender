package supervise

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestTickRecordsDailyActivityRollupAndSkipsDryRun(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	w := newWorld(t, true, false)
	w.adapters[state.Primary] = &fakeAdapter{name: state.Primary, obs: decide.Observation{State: decide.Idle}}

	dryOpts := w.opts(now)
	dryOpts.DryRun = true
	if _, err := Tick(context.Background(), w.cfg, dryOpts); err != nil {
		t.Fatalf("dry-run tick: %v", err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.ActivityRollupFileName)); !os.IsNotExist(err) {
		t.Fatalf("dry-run created %s: %v", state.ActivityRollupFileName, err)
	}

	res, err := Tick(context.Background(), w.cfg, w.opts(now))
	if err != nil {
		t.Fatalf("wake tick: %v", err)
	}
	if res.Action != string(decide.Wake) {
		t.Fatalf("expected wake, got %s", res.Action)
	}

	w.adapters[state.Primary] = &fakeAdapter{name: state.Primary, obs: decide.Observation{State: decide.Idle, ActiveChildren: 1}}
	res, err = Tick(context.Background(), w.cfg, w.opts(now.Add(5*time.Minute)))
	if err != nil {
		t.Fatalf("withheld tick: %v", err)
	}
	if res.Action != string(decide.None) {
		t.Fatalf("expected none, got %s", res.Action)
	}

	if err := control.Save(w.dir, control.File{Enabled: true, Paused: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := Tick(context.Background(), w.cfg, w.opts(now.Add(10*time.Minute))); err != nil {
		t.Fatalf("paused tick: %v", err)
	}

	got, ok := state.LoadActivityRollup(w.dir)
	if !ok || got == nil {
		t.Fatalf("expected recorded activity rollup")
	}
	if !got.Since.Equal(now) || !got.LastAt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("range: since=%s lastAt=%s", got.Since, got.LastAt)
	}
	if len(got.Days) != 1 || got.Days[0].Day != "2026-11-10" {
		t.Fatalf("days: %+v", got.Days)
	}
	d := got.Days[0]
	if d.Sends["wake"] != 1 || d.WithheldWakes["child_busy"] != 1 || d.ChecksSentNothing["child_busy"] != 1 || d.ChecksSentNothing["paused"] != 1 || d.WithheldWakes["paused"] != 0 {
		t.Fatalf("unexpected counts: %+v", d)
	}
}

func TestTickRollupWriteFailureNeverFailsCheck(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	w := newWorld(t, true, false)
	w.adapters[state.Primary] = &fakeAdapter{name: state.Primary, obs: decide.Observation{State: decide.Idle}}

	if err := os.Mkdir(filepath.Join(w.dir, state.ActivityRollupFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := Tick(context.Background(), w.cfg, w.opts(now))
	if err != nil {
		t.Fatalf("tick failed because of rollup sidecar: %v", err)
	}
	if res.Action != string(decide.Wake) || !res.Recorded {
		t.Fatalf("unexpected result: %+v", res)
	}
	warned := false
	for _, msg := range res.Warnings {
		if strings.Contains(msg, "daily activity rollup") {
			warned = true
			break
		}
	}
	if !warned {
		t.Fatalf("expected rollup warning, got %v", res.Warnings)
	}
}
