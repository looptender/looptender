package supervise

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
	"github.com/looptender/looptender/internal/testturn"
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

func TestWakeCacheLabelsEachIdleWake(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	plain := newWorld(t, true, false)
	plain.primary(decide.Observation{State: decide.Idle})
	m := time.Minute
	for i, c := range []struct {
		at    time.Duration
		ended time.Duration
	}{
		{0, 0},
		{5 * m, 2 * m},
		{65 * m, 6 * m},
		{130 * m, 70 * m},
		{400 * m, 131 * m},
		{405 * m, 410 * m},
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
	if g := readWakeCache(t, plain); g == nil || g.Days[0] != (state.WakeCacheDay{Day: "2026-11-09", Unknown: 6}) {
		t.Fatalf("plain record %+v", g)
	}
}

func TestWakeCacheUsesTheConfiguredLifetime(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	p.turnEnded = t0.Add(-10 * time.Minute)
	runTick(t, w, t0)
	w.cfg.Loop.Progress.PromptCacheLifetime = config.Duration{Duration: 5 * time.Minute}
	p.turnEnded = t0
	runTick(t, w, t0.Add(10*time.Minute))
	f := readWakeCache(t, w)
	if f.LifetimeNs != int64(5*time.Minute) || len(f.Days) != 1 || f.Days[0] != (state.WakeCacheDay{Day: "2026-11-09", Cold: 1}) {
		t.Fatalf("record %+v", f)
	}
}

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

func TestWakeCacheRelabelsFromTheWakesOwnTurn(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	warm := adapter.TurnUsage{ID: "turn-b", Input: n(100000), CachedInput: n(99000)}
	cold := adapter.TurnUsage{ID: "turn-b", Input: n(100000), CachedInput: n(1000)}
	newTick := func(t *testing.T) (*tick, *fakeAdapter) {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		p.turnEnded = t0.Add(-5 * time.Minute)
		tk := &tick{loop: w.cfg.Loop, cfg: w.cfg, now: t0, res: &Result{}}
		tk.recordWakeCache(p)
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
		tk.st.LastSendAttemptAt = t0.Add(2 * time.Minute)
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

type headlessSendStub struct {
	*runner.Headless
	dir string
}

func (s *headlessSendStub) Send(context.Context, string, adapter.Mode) error {
	_ = os.Remove(filepath.Join(s.dir, "exit"))
	return nil
}

func TestWakeCacheLabelsHeadlessIdleWakesFromTurnTimes(t *testing.T) {
	t.Run("cross-platform headless TurnEndReader survives Send removing exit", func(t *testing.T) {
		stateDir := t.TempDir()
		targetDir := filepath.Join(stateDir, "targets", "primary")
		if err := os.MkdirAll(targetDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		cfg := config.Config{
			Version: 1,
			Loop: config.Loop{
				Name:     "example-headless",
				StateDir: stateDir,
				Prompt:   "Continue.",
				Agent:    config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: "absent"}},
			},
		}
		stub := &headlessSendStub{
			Headless: runner.NewClaude(config.Claude{CLI: "absent"}, targetDir),
			dir:      targetDir,
		}
		opts := func(at time.Time) Options {
			return Options{
				Now: at,
				NewAdapter: func(config.Agent, string, string) (adapter.Adapter, error) {
					return stub, nil
				},
			}
		}

		res, err := Tick(context.Background(), &cfg, opts(t0))
		if err != nil || res.Action != string(decide.Wake) {
			t.Fatalf("first wake: %+v %v", res, err)
		}

		writeFinished := func(at time.Time) {
			t.Helper()
			runJSON := `{"pid":1,"stopKey":"k","startedAt":"` + at.Add(-time.Minute).Format(time.RFC3339) + `","argv0":"absent","liveness":"lock"}`
			out := `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","terminal_reason":"completed","session_id":"00000000-0000-4000-8000-000000000001"}`
			for name, body := range map[string]string{"run.json": runJSON, "stdout": out, "exit": "0\n"} {
				if err := os.WriteFile(filepath.Join(targetDir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chtimes(filepath.Join(targetDir, "exit"), at, at); err != nil {
				t.Fatal(err)
			}
		}

		writeFinished(t0.Add(2 * time.Minute))
		res, err = Tick(context.Background(), &cfg, opts(t0.Add(10*time.Minute)))
		if err != nil || res.Action != string(decide.Wake) {
			t.Fatalf("warm wake: %+v %v", res, err)
		}

		writeFinished(t0.Add(15 * time.Minute))
		res, err = Tick(context.Background(), &cfg, opts(t0.Add(90*time.Minute)))
		if err != nil || res.Action != string(decide.Wake) {
			t.Fatalf("cold wake: %+v %v", res, err)
		}

		f, err := state.LoadWakeCache(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		if f == nil || len(f.Days) != 1 || f.Days[0] != (state.WakeCacheDay{Day: "2026-11-09", Warm: 1, Cold: 1, Unknown: 1}) {
			t.Fatalf("wakeCache=%+v", f)
		}
		if f.Last == nil || f.Last.Label != wakecache.Cold || f.Last.Source != wakecache.FromTimes {
			t.Fatalf("last=%+v", f.Last)
		}
	})

	t.Run("real headless runner turn lifecycle", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("uses POSIX shell stand-in CLI")
		}
		stateDir := t.TempDir()
		testturn.EndAtCleanup(t, stateDir)
		cli := filepath.Join(t.TempDir(), "fake-claude")
		testexec.Script(t, cli, "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"stop_reason\":\"end_turn\",\"terminal_reason\":\"completed\",\"session_id\":\"00000000-0000-4000-8000-000000000001\"}'\n")
		if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		cfg := config.Config{
			Version: 1,
			Loop: config.Loop{
				Name:     "example-headless-live",
				StateDir: stateDir,
				Prompt:   "Continue.",
				Agent:    config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: cli, Workdir: stateDir}},
			},
		}
		targetDir := filepath.Join(stateDir, "targets", "primary")
		waitDone := func() {
			t.Helper()
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				st, err := runner.Dir(targetDir).Status()
				if err == nil && st.Phase == runner.Finished {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatal("headless turn did not finish")
		}
		runAt := func(at time.Time) {
			t.Helper()
			res, err := Tick(context.Background(), &cfg, Options{Now: at})
			if err != nil || res.Action != string(decide.Wake) {
				t.Fatalf("tick at %v: %+v %v", at, res, err)
			}
			waitDone()
		}

		runAt(t0)
		if err := os.Chtimes(filepath.Join(targetDir, "exit"), t0.Add(2*time.Minute), t0.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		runAt(t0.Add(10 * time.Minute))
		if err := os.Chtimes(filepath.Join(targetDir, "exit"), t0.Add(15*time.Minute), t0.Add(15*time.Minute)); err != nil {
			t.Fatal(err)
		}
		runAt(t0.Add(90 * time.Minute))

		f, err := state.LoadWakeCache(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		if f == nil || len(f.Days) != 1 || f.Days[0] != (state.WakeCacheDay{Day: "2026-11-09", Warm: 1, Cold: 1, Unknown: 1}) {
			t.Fatalf("wakeCache=%+v", f)
		}
		if f.Last == nil || f.Last.Label != wakecache.Cold || f.Last.Source != wakecache.FromTimes {
			t.Fatalf("last=%+v", f.Last)
		}
	})
}
