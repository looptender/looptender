//go:build unix

package main

import (
	"os"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func restartingLoop(t *testing.T, stateDir string, now time.Time, by *state.Routine) scheduleStatus {
	t.Helper()
	gaps := []time.Duration{10 * time.Minute, 10 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	return describeSchedule(&config.Loop{StateDir: stateDir}, state.File{CheckedAt: now.Add(-time.Minute), ScheduleGaps: gaps, StartedBy: by}, control.File{Enabled: true}, &daemonStatus{State: "not_recorded"}, now)
}

func TestARestartingDaemonIsNotCalledAnExternalScheduler(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for name, c := range map[string]struct {
		events []state.Event
		ticks  bool
	}{
		"no daemon on record":                {nil, true},
		"daemon ran the last check":          {[]state.Event{{At: now.Add(-time.Hour), Reason: "started"}}, false},
		"stopped after the last check":       {[]state.Event{{At: now.Add(-time.Hour), Reason: "started"}, {At: now.Add(-30 * time.Second), Reason: "stopped"}}, false},
		"stopped well before that check":     {[]state.Event{{At: now.Add(-2 * time.Hour), Reason: "started"}, {At: now.Add(-time.Hour), Reason: "stopped"}}, true},
		"started again after the last check": {[]state.Event{{At: now.Add(-2 * time.Hour), Reason: "started"}, {At: now.Add(-time.Hour), Reason: "stopped"}, {At: now.Add(-10 * time.Second), Reason: "started"}}, true},
	} {
		dir := t.TempDir()
		for _, ev := range c.events {
			ev.Loop, ev.Event = "example-loop", "daemon"
			if err := state.Append(dir, ev); err != nil {
				t.Fatal(err)
			}
		}
		s := restartingLoop(t, dir, now, nil)
		if (s.CheckedBy == "ticks") != c.ticks || (tickCadenceSentence(s, now) != "") != c.ticks {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestAnInstalledServiceIsNotCalledAnExternalScheduler(t *testing.T) {
	f := newServiceFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	if err := os.MkdirAll(f.cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if s := restartingLoop(t, f.cfg.Loop.StateDir, now, nil); s.CheckedBy != "ticks" {
		t.Fatalf("before the service: %+v", s)
	}
	if code, _, errs := f.call(t, "install"); code != exitOK {
		t.Fatalf("install: %d %s", code, errs)
	}
	before := scheduleServiceHost
	scheduleServiceHost = func() serviceHost { return f.host }
	t.Cleanup(func() { scheduleServiceHost = before })
	if s := restartingLoop(t, f.cfg.Loop.StateDir, now, nil); s.CheckedBy != "" {
		t.Fatalf("with the service: %+v", s)
	}
	if s := restartingLoop(t, f.cfg.Loop.StateDir, now, &state.Routine{Source: state.RoutineBBAutomation, Routine: "auto_example01"}); s.CheckedBy != "ticks" {
		t.Fatalf("a named automation: %+v", s)
	}
}
