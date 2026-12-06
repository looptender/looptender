package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/wakecache"
)

func readWakeCache(t *testing.T, w *world) *state.WakeCache {
	t.Helper()
	f, err := state.LoadWakeCache(w.cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Each accepted idle wake is counted with a label made from the previous
// turn's end and the cache lifetime: warm inside it, cold at or past it,
// unknown with no turn end on record. Every check still wakes, exactly as a
// loop whose adapter knows no turn end: the record feeds no decision.
func TestWakeCacheLabelsEachIdleWake(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	plain := newWorld(t, true, false)
	plain.primary(decide.Observation{State: decide.Idle})
	m := time.Minute
	for i, c := range []struct {
		at    time.Duration // the check
		ended time.Duration // the previous turn's end; 0 for not known
	}{
		{0, 0},             // unknown
		{5 * m, 2 * m},     // 3 minutes after: warm
		{65 * m, 6 * m},    // 59 minutes after: warm
		{130 * m, 70 * m},  // exactly an hour after: cold
		{400 * m, 131 * m}, // hours after: cold
		{405 * m, 410 * m}, // the turn "ended" after the wake: unknown
	} {
		p.turnEnded = time.Time{}
		if c.ended != 0 {
			p.turnEnded = t0.Add(c.ended)
		}
		got, want := runTick(t, w, t0.Add(c.at)), runTick(t, plain, t0.Add(c.at))
		if got.Action != string(decide.Wake) || got.Action != want.Action || got.Reason != want.Reason {
			t.Fatalf("check %d: %s (%s), plain %s (%s)", i, got.Action, got.Reason, want.Action, want.Reason)
		}
	}
	f := readWakeCache(t, w)
	if f == nil || f.LifetimeNs != int64(time.Hour) || len(f.Days) != 1 || f.Days[0] != (state.WakeCacheDay{Day: "2026-11-09", Warm: 2, Cold: 2, Unknown: 2}) {
		t.Fatalf("record %+v", f)
	}
	if f.Last == nil || !f.Last.At.Equal(t0.Add(405*m)) || f.Last.Label != wakecache.Unknown {
		t.Fatalf("last %+v", f.Last)
	}
	// The other loop's adapter gave no turn end: every wake unknown.
	if g := readWakeCache(t, plain); g == nil || g.Days[0] != (state.WakeCacheDay{Day: "2026-11-09", Unknown: 6}) {
		t.Fatalf("plain record %+v", g)
	}
}

// The configured lifetime is the one used, and a record made with another
// lifetime starts over at the next wake.
func TestWakeCacheUsesTheConfiguredLifetime(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	p.turnEnded = t0.Add(-10 * time.Minute)
	runTick(t, w, t0) // ten minutes after, default one hour: warm
	w.cfg.Loop.Progress.PromptCacheLifetime = config.Duration{Duration: 5 * time.Minute}
	p.turnEnded = t0
	runTick(t, w, t0.Add(10*time.Minute)) // ten minutes after, five-minute lifetime: cold
	f := readWakeCache(t, w)
	if f.LifetimeNs != int64(5*time.Minute) || len(f.Days) != 1 || f.Days[0] != (state.WakeCacheDay{Day: "2026-11-09", Cold: 1}) {
		t.Fatalf("record %+v", f)
	}
}

// What is not counted: a wake the adapter did not accept, a dry run, a check
// that sends no idle wake, and anything while the record cannot be read.
func TestWakeCacheCountsOnlyAcceptedIdleWakes(t *testing.T) {
	t.Run("a failed send", func(t *testing.T) {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		p.sendErr = os.ErrDeadlineExceeded
		_, _ = Tick(context.Background(), w.cfg, w.opts(t0))
		if f := readWakeCache(t, w); f != nil {
			t.Fatalf("%+v", f)
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.primary(decide.Observation{State: decide.Idle})
		o := w.opts(t0)
		o.DryRun = true
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
		if f := readWakeCache(t, w); f != nil {
			t.Fatalf("%+v", f)
		}
	})
	t.Run("a working session", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.primary(decide.Observation{State: decide.Active})
		runTick(t, w, t0)
		if f := readWakeCache(t, w); f != nil {
			t.Fatalf("%+v", f)
		}
	})
	t.Run("a record that cannot be read", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.primary(decide.Observation{State: decide.Idle})
		path := filepath.Join(w.cfg.Loop.StateDir, state.WakeCacheName)
		if err := os.MkdirAll(w.cfg.Loop.StateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if res := runTick(t, w, t0); res.Action != string(decide.Wake) {
			t.Fatalf("%+v", res)
		}
		if b, _ := os.ReadFile(path); string(b) != "{" {
			t.Fatalf("rewritten: %s", b)
		}
	})
}

// The token counts of the turn an idle wake started replace that wake's
// label from times, when they have the shape that is read; and only for that
// wake's own turn.
func TestWakeCacheRelabelsFromTheWakesOwnTurn(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	warm := adapter.TurnUsage{ID: "turn-b", Input: n(100000), CachedInput: n(99000)}
	cold := adapter.TurnUsage{ID: "turn-b", Input: n(100000), CachedInput: n(1000)}
	newTick := func(t *testing.T) (*tick, *fakeAdapter) {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		p.turnEnded = t0.Add(-5 * time.Minute)
		tk := &tick{loop: w.cfg.Loop, cfg: w.cfg, now: t0, res: &Result{}}
		tk.recordWakeCache(p) // warm by times
		tk.st.LastSendAttemptAt = t0
		tk.now = t0.Add(5 * time.Minute)
		return tk, p
	}
	day := func(t *testing.T, tk *tick) state.WakeCacheDay {
		f, err := state.LoadWakeCache(tk.loop.StateDir)
		if err != nil || f == nil || len(f.Days) != 1 {
			t.Fatalf("%+v %v", f, err)
		}
		return f.Days[0]
	}
	t.Run("counts say cold: the estimate from times is replaced", func(t *testing.T) {
		tk, _ := newTick(t)
		tk.relabelWakeCache(cold)
		if got := day(t, tk); got != (state.WakeCacheDay{Day: "2026-11-09", Cold: 1, FromTokens: 1}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("counts say warm", func(t *testing.T) {
		tk, _ := newTick(t)
		tk.relabelWakeCache(warm)
		if got := day(t, tk); got != (state.WakeCacheDay{Day: "2026-11-09", Warm: 1, FromTokens: 1}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("counts of another shape: the label from times stays", func(t *testing.T) {
		tk, _ := newTick(t)
		tk.relabelWakeCache(adapter.TurnUsage{ID: "turn-b", Input: n(100), CachedInput: n(90000), CacheWriteInput: n(5)})
		tk.relabelWakeCache(adapter.TurnUsage{ID: "turn-b", Output: n(50)})
		if got := day(t, tk); got != (state.WakeCacheDay{Day: "2026-11-09", Warm: 1}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("the turn read at the wake's own check is the one before it", func(t *testing.T) {
		tk, _ := newTick(t)
		tk.now = t0
		tk.relabelWakeCache(cold)
		if got := day(t, tk); got != (state.WakeCacheDay{Day: "2026-11-09", Warm: 1}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("something else was sent since the wake: not its turn", func(t *testing.T) {
		tk, _ := newTick(t)
		tk.st.LastSendAttemptAt = t0.Add(2 * time.Minute) // a nudge or re-prompt
		tk.relabelWakeCache(cold)
		if got := day(t, tk); got != (state.WakeCacheDay{Day: "2026-11-09", Warm: 1}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("a dry run relabels nothing", func(t *testing.T) {
		tk, _ := newTick(t)
		tk.opts.DryRun = true
		tk.relabelWakeCache(cold)
		if got := day(t, tk); got != (state.WakeCacheDay{Day: "2026-11-09", Warm: 1}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("a turn is relabelled once", func(t *testing.T) {
		tk, _ := newTick(t)
		tk.relabelWakeCache(cold)
		tk.relabelWakeCache(warm)
		if got := day(t, tk); got != (state.WakeCacheDay{Day: "2026-11-09", Cold: 1, FromTokens: 1}) {
			t.Fatalf("%+v", got)
		}
	})
}

// recordWakeCache counts nothing in a dry run. No check reaches it in one
// today (a dry run never sends), so it is called directly.
func TestWakeCacheRecordsNothingInADryRunDirectly(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	p.turnEnded = t0.Add(-time.Minute)
	tk := &tick{loop: w.cfg.Loop, cfg: w.cfg, now: t0, res: &Result{}, opts: Options{DryRun: true}}
	tk.recordWakeCache(p)
	if f := readWakeCache(t, w); f != nil {
		t.Fatalf("a dry run recorded %+v", f)
	}
	tk.opts.DryRun = false
	tk.recordWakeCache(p)
	if f := readWakeCache(t, w); f == nil || f.Days[0].Warm != 1 {
		t.Fatalf("not recorded outside a dry run: %+v", f)
	}
}
