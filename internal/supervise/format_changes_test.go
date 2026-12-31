package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestAFormatChangeIsRecordedOncePerAppVersion(t *testing.T) {
	w := newWorld(t, true, false)
	f := &shapeFake{fakeAdapter: w.primary(decide.Observation{State: decide.Active}), shapes: []adapter.UnrecognizedShape{
		{Source: "codex_events", Kind: "field", Key: "missing.turn.completed.usage"},
		{Source: "codex_events", Kind: "event_type", Key: "example.new"},
		{Source: "codex_events", Kind: "error_code", Key: "code:example_code"},
		{Source: "claude_result", Kind: "enum_value", Key: "stop_reason:example"},
	}}
	reads, version := 0, "1.2.3"
	tick := func(at time.Time, dry bool) error {
		o := w.opts(at)
		o.DryRun = dry
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
		o.AppVersion = func(context.Context, config.Agent) string { reads++; return version }
		_, err := Tick(context.Background(), w.cfg, o)
		return err
	}
	changes := func() []state.FormatChange {
		t.Helper()
		rec, err := state.LoadFormatChanges(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		return rec.Changes
	}
	if err := tick(t0, true); err != nil || reads != 0 || len(changes()) != 0 {
		t.Fatalf("a dry run: %v, %d reads, %+v", err, reads, changes())
	}
	for i := range 3 {
		if err := tick(t0.Add(time.Duration(i)*10*time.Minute), false); err != nil {
			t.Fatal(err)
		}
	}
	got := changes()
	if reads != 1 || len(got) != 2 || got[0].Version != "1.2.3" || got[0].Key != "missing.turn.completed.usage" || got[1].Key != "example.new" {
		t.Fatalf("%d reads, %+v", reads, got)
	}
	version = "1.3.0"
	f.obs, f.obsErr = decide.Observation{State: decide.Unknown}, errors.New("example: unexpected JSON")
	_ = tick(t0.Add(25*time.Hour), false)
	if got = changes(); reads != 2 || len(got) != 4 || got[3].Version != "1.3.0" {
		t.Fatalf("after an update, with an agent that cannot be read: %d reads, %+v", reads, got)
	}
}

func TestADamagedRecordOfFormatChangesIsKept(t *testing.T) {
	w := newWorld(t, true, false)
	f := &shapeFake{fakeAdapter: w.primary(decide.Observation{State: decide.Active}), shapes: []adapter.UnrecognizedShape{{Source: "bb_status", Kind: "field", Key: "missing.thread.status"}}}
	path := filepath.Join(w.dir, state.FormatChangesName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := w.opts(t0)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "{" {
		t.Fatalf("%q %v", b, err)
	}
}
