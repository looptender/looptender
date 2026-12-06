package supervise

import (
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// U13: with the owner's switch off (or its file unreadable), a loop whose own
// timing is on makes no timing step from the next check; its own setting is
// left as written, and with the switch on again the same check steps up.
func TestOwnerSwitchOffStopsTimingSteps(t *testing.T) {
	for name, owner := range map[string]config.OwnerTiming{"off": {Off: true}, "unreadable": {Unreadable: true}} {
		w := stepsWorld(t)
		w.primary(decide.Observation{State: decide.Idle})
		nearReset(t, w, t0)
		w.cfg.Loop.OwnerTiming = owner
		res := runTick(t, w, t0)
		st := loadState(t, w)
		if large := w.adapters["example-large"]; large != nil && large.activated > 0 || res.Timing != nil || st.Target() != state.Primary || st.Timing != nil && st.Timing.LastMove != nil {
			t.Fatalf("%s: timing acted: %+v, target %s", name, res.Timing, st.Target())
		}
		if !w.cfg.Loop.Timing.Enabled || !w.cfg.Loop.TimingOn() || w.cfg.Loop.TimingActive() {
			t.Fatalf("%s: the loop's own setting changed or the switch was ignored: %+v", name, w.cfg.Loop.Timing)
		}
		// On again: the loop's own setting applies as it is.
		w.cfg.Loop.OwnerTiming = config.OwnerTiming{}
		res = runTick(t, w, t0.Add(time.Minute))
		if res.Timing == nil || res.Timing.Outcome != "applied" || loadState(t, w).Target() != "example-large" {
			t.Fatalf("%s, then on: %+v", name, res.Timing)
		}
	}
}

// A loop timing left on a step returns to primary when the switch is turned
// off, as when its own timing is turned off, but only at a turn boundary:
// never while a turn runs.
func TestOwnerSwitchOffReturnsOnlyAtATurnBoundary(t *testing.T) {
	onStep := func(t *testing.T, w *world, obs decide.State) *fakeAdapter {
		editState(t, w, func(s *state.File) {
			s.ActiveTarget, s.TargetSetBy = "example-large", state.SetByTiming
			s.Timing = &state.TimingRecord{LastMove: &state.TimingMove{At: t0.Add(-3 * time.Hour), From: state.Primary, To: "example-large", Action: "up", Window: "seven_day", ResetsAt: t0.Add(3 * time.Hour)}}
		})
		a := &fakeAdapter{name: "example-large", obs: decide.Observation{State: obs}}
		w.adapters["example-large"] = a
		w.cfg.Loop.OwnerTiming = config.OwnerTiming{Off: true}
		return a
	}
	// A turn is running: nothing moves.
	w := stepsWorld(t)
	p := w.primary(decide.Observation{State: decide.Idle})
	onStep(t, w, decide.Active)
	res := runTick(t, w, t0)
	if st := loadState(t, w); p.activated != 0 || st.Target() != "example-large" || st.TargetSetBy != state.SetByTiming {
		t.Fatalf("moved during a turn: activated %d, %s by %s, %+v", p.activated, st.Target(), st.TargetSetBy, res.Timing)
	}
	if res.Timing == nil || res.Timing.Outcome != "stay" || res.Timing.Text != "return to primary: timing is off on this device by the owner's switch" {
		t.Fatalf("note: %+v", res.Timing)
	}
	// The turn ended: back to primary.
	w = stepsWorld(t)
	p = w.primary(decide.Observation{State: decide.Idle})
	onStep(t, w, decide.Idle)
	res = runTick(t, w, t0)
	st := loadState(t, w)
	if p.activated != 1 || st.Target() != state.Primary || st.TargetSetBy != state.SetByConfiguration || res.Timing == nil || res.Timing.Outcome != "applied" {
		t.Fatalf("at the boundary: activated %d, %s by %s, %+v", p.activated, st.Target(), st.TargetSetBy, res.Timing)
	}
}

// With the switch off, timing's own probes stop: the probes are exactly
// those of a loop with timing off.
func TestOwnerSwitchOffProbesAsTimingOff(t *testing.T) {
	week, short := t0.Add(80*time.Hour), t0.Add(3*time.Hour)
	offsets := []time.Duration{0, time.Hour, 5 * time.Hour, 13 * time.Hour, 25 * time.Hour}
	want := tickTimes(t, timingWorld(t, nil), week, short, offsets...)
	w := timingWorld(t, timingOn(time.Hour, 6*time.Hour))
	w.cfg.Loop.OwnerTiming = config.OwnerTiming{Off: true}
	if got := tickTimes(t, w, week, short, offsets...); !slices.Equal(got, want) {
		t.Fatalf("switch off changed the probes:\n%v\nwant %v", got, want)
	}
	// Control: with the switch on the same loop probes its first route.
	w = timingWorld(t, timingOn(time.Hour, 6*time.Hour))
	if got := primaryProbes(tickTimes(t, w, week, short, offsets...)); len(got) == 0 {
		t.Fatal("with the switch on there were no timing probes; the comparison proves nothing")
	}
}
