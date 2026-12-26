package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

func soonerLoop(t *testing.T, online func(context.Context) bool) *config.Config {
	t.Helper()
	cfg := &config.Config{Loop: config.Loop{StateDir: t.TempDir()}}
	cfg.Loop.Daemon.Interval.Duration = time.Hour
	cfg.Loop.Daemon.ControlPoll.Duration = 5 * time.Millisecond
	oldEvery, oldCheck := networkRecheck, connectivity
	networkRecheck = 20 * time.Millisecond
	connectivity = func(*config.Config) func(context.Context) bool { return online }
	t.Cleanup(func() { networkRecheck, connectivity = oldEvery, oldCheck })
	return cfg
}

func noWake(context.Context) bool { return false }

func wait(t *testing.T, cfg *config.Config) time.Duration {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if !waitForNextWithPoll(ctx, cfg, controlSignature(cfg.Loop.StateDir), nil, noWake) || ctx.Err() != nil {
		t.Fatalf("the wait did not end early: %v", ctx.Err())
	}
	return time.Since(start)
}

func TestDaemonChecksAsSoonAsTheNetworkIsBack(t *testing.T) {
	var calls atomic.Int32
	back := time.Now().Add(150 * time.Millisecond)
	cfg := soonerLoop(t, func(context.Context) bool { calls.Add(1); return time.Now().After(back) })
	if err := state.Save(cfg.Loop.StateDir, state.File{NetworkDownSince: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	took := wait(t, cfg)
	if n := calls.Load(); n < 2 || n > 10 || took > time.Second {
		t.Fatalf("%d connectivity checks, %s", n, took)
	}
}

func TestDaemonChecksConnectivityOnlyWhileDown(t *testing.T) {
	var calls atomic.Int32
	cfg := soonerLoop(t, func(context.Context) bool { calls.Add(1); return false })
	cfg.Loop.Daemon.Interval.Duration = 300 * time.Millisecond
	wait(t, cfg)
	if n := calls.Load(); n != 0 {
		t.Fatalf("%d connectivity checks with the network up", n)
	}
	if err := state.Save(cfg.Loop.StateDir, state.File{NetworkDownSince: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	wait(t, cfg)
	if n := calls.Load(); n < 5 || n > 16 {
		t.Fatalf("%d connectivity checks in 300ms at most one per 20ms", n)
	}
}

func TestDaemonConnectivityCheckWaitsForTheTickLock(t *testing.T) {
	var calls atomic.Int32
	cfg := soonerLoop(t, func(context.Context) bool { calls.Add(1); return true })
	cfg.Loop.Daemon.Interval.Duration = 200 * time.Millisecond
	if err := state.Save(cfg.Loop.StateDir, state.File{NetworkDownSince: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	took := wait(t, cfg)
	l.Release()
	if n := calls.Load(); n != 0 || took < 180*time.Millisecond {
		t.Fatalf("%d checks made beside a held lock; the wait ended after %s", n, took)
	}
}

func TestDaemonChecksAtAKnownLimitReset(t *testing.T) {
	cfg := soonerLoop(t, nil)
	var reset time.Time
	for try := 1; ; try++ {
		if try > 50 {
			t.Fatal("50 saves each left less than 20 ms before a reset 100 ms ahead")
		}
		reset = time.Now().Add(100 * time.Millisecond)
		if err := state.Save(cfg.Loop.StateDir, state.File{LimitResetsAt: reset}); err != nil {
			t.Fatal(err)
		}
		if time.Until(reset) > 20*time.Millisecond {
			break
		}
	}
	wait(t, cfg)
	if ended := time.Now(); ended.Before(reset) || ended.Sub(reset) > time.Second {
		t.Fatalf("the wait ended %s after the reset", ended.Sub(reset))
	}
	now := time.Now()
	for _, reset := range []time.Time{now.Add(2 * time.Hour), now.Add(-time.Minute)} {
		if err := state.Save(cfg.Loop.StateDir, state.File{LimitResetsAt: reset}); err != nil {
			t.Fatal(err)
		}
		if p := planWait(cfg, now); !p.deadline.Equal(now.Add(time.Hour)) {
			t.Fatalf("reset %s moved the deadline to %s", reset.Sub(now), p.deadline.Sub(now))
		}
	}
}

func TestDaemonHandsItsFindingToAHeldLoopsCheckAndStopsLooking(t *testing.T) {
	for _, hold := range []string{"paused", "stopped"} {
		t.Run(hold, func(t *testing.T) {
			var calls atomic.Int32
			cfg := soonerLoop(t, func(context.Context) bool { calls.Add(1); return true })
			cfg.Loop.Name = "example-loop"
			dir := cfg.Loop.StateDir
			since := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
			if err := state.Save(dir, state.File{NetworkDownSince: since}); err != nil {
				t.Fatal(err)
			}
			if _, err := control.Update(dir, func(f *control.File) { f.Enabled, f.Paused, f.Stop = true, hold == "paused", hold == "stopped" }); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			next, back := waitForNextSeeingNetwork(ctx, cfg, waitSignature(dir), nil, noWake)
			if !next || back.IsZero() || calls.Load() != 1 {
				t.Fatalf("next=%t finding=%v connectivity checks=%d", next, back, calls.Load())
			}
			e := env{ctx: withNetworkSeenBack(context.Background(), back)}
			opts := tickOptions(e, cfg, false)
			if !opts.NetworkSeenBack.Equal(back) {
				t.Fatalf("the finding did not reach the check: %v", opts.NetworkSeenBack)
			}
			if plain := tickOptions(env{ctx: context.Background()}, cfg, false); !plain.NetworkSeenBack.IsZero() {
				t.Fatalf("a check the daemon's finding did not start carries one: %v", plain.NetworkSeenBack)
			}
			opts.Online = func(context.Context) bool { t.Fatal("the held check made a connectivity check"); return false }
			opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) {
				return nil, errors.New("fictional: no session in this fixture")
			}
			r, _ := supervise.Tick(context.Background(), cfg, opts)
			st, err := state.Load(dir)
			if err != nil || !st.NetworkDownSince.IsZero() || r.Network != "restored" || st.SendsRecorded != 0 {
				t.Fatalf("since=%v network=%q sends=%d %v", st.NetworkDownSince, r.Network, st.SendsRecorded, err)
			}
			if p := planWait(cfg, time.Now()); p.online != nil {
				t.Fatal("the daemon still plans connectivity checks after the record was cleared")
			}
			cfg.Loop.Daemon.Interval.Duration = 200 * time.Millisecond
			before := calls.Load()
			start := time.Now()
			if !waitForNextWithPoll(ctx, cfg, waitSignature(dir), nil, noWake) || time.Since(start) < 150*time.Millisecond || calls.Load() != before {
				t.Fatalf("after the record was cleared: waited %s, connectivity checks %d", time.Since(start), calls.Load()-before)
			}
		})
	}
}
