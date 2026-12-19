package supervise

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
)

func TestQuotaHoldThresholdAtTurnEnd(t *testing.T) {
	saveUsage := func(t *testing.T, w *world, usageAt time.Time, windows []probe.UsageWindow) {
		t.Helper()
		reg := &health.Registry{Candidates: map[string]*health.Entry{}}
		id := probe.UsageIdentity(w.cfg.Loop.PrimaryCandidate())
		reg.Record("primary", probe.Result{
			OK:            true,
			Tier:          probe.Scheduled,
			At:            usageAt,
			UsageIdentity: id,
			Usage: &probe.Usage{
				At:       usageAt,
				Source:   probe.UsageSourceClaude,
				Identity: id,
				Windows:  windows,
			},
		})
		if err := reg.Save(w.cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("loop with no fallback holds at idle turn boundary when named window reaches share", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
		w.primary(decide.Observation{State: decide.Idle})
		reset := t0.Add(24 * time.Hour)
		saveUsage(t, w, t0.Add(-10*time.Minute), []probe.UsageWindow{
			{Key: "five_hour", Used: 0.25, ResetsAt: &reset},
			{Key: "seven_day", Used: 0.82, ResetsAt: &reset},
		})

		res, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.AwaitUser) {
			t.Fatalf("Tick() = %+v, want Action=await_user", res)
		}
		if !strings.Contains(res.Reason, "seven_day") || !strings.Contains(res.Reason, "82%") || !strings.Contains(res.Reason, "80%") {
			t.Fatalf("unexpected Reason = %q", res.Reason)
		}
		ctl, err := control.Load(w.cfg.Loop.StateDir)
		if err != nil {
			t.Fatalf("control.Load() error = %v", err)
		}
		if !ctl.AwaitingUser || ctl.Note != res.Reason {
			t.Fatalf("expected persisted awaiting_user hold, got %+v", ctl)
		}
	})

	t.Run("does not hold when different window reaches share while named window is below share", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
		w.primary(decide.Observation{State: decide.Idle})
		reset := t0.Add(24 * time.Hour)
		saveUsage(t, w, t0.Add(-10*time.Minute), []probe.UsageWindow{
			{Key: "five_hour", Used: 0.95, ResetsAt: &reset},
			{Key: "seven_day", Used: 0.60, ResetsAt: &reset},
		})

		res, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Wake) {
			t.Fatalf("expected Wake when named window is below share, got %+v", res)
		}
	})

	t.Run("does not hold when named window is absent from reading", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
		w.primary(decide.Observation{State: decide.Idle})
		reset := t0.Add(24 * time.Hour)
		saveUsage(t, w, t0.Add(-10*time.Minute), []probe.UsageWindow{
			{Key: "five_hour", Used: 0.99, ResetsAt: &reset},
		})

		res, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Wake) {
			t.Fatalf("expected Wake when named window is absent, got %+v", res)
		}
	})

	t.Run("unnamed window holds on highest active window via AccountQuota", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Account = "acct-example-1"
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Share: 0.85}
		w.primary(decide.Observation{State: decide.Idle})
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountQuota = func(acct string) (probe.Usage, bool) {
			if acct != "acct-example-1" {
				return probe.Usage{}, false
			}
			return probe.Usage{
				At:     t0.Add(-5 * time.Minute),
				Source: probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{
					{Key: "five_hour", Used: 0.40, ResetsAt: &reset},
					{Key: "seven_day", Used: 0.90, ResetsAt: &reset},
				},
			}, true
		}

		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.AwaitUser) || !strings.Contains(res.Reason, "seven_day") {
			t.Fatalf("expected AwaitUser naming seven_day, got %+v", res)
		}
	})

	t.Run("does not hold on stale reading", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
		w.primary(decide.Observation{State: decide.Idle})
		reset := t0.Add(24 * time.Hour)
		saveUsage(t, w, t0.Add(-7*time.Hour), []probe.UsageWindow{
			{Key: "seven_day", Used: 0.95, ResetsAt: &reset},
		})

		res, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Wake) {
			t.Fatalf("expected Wake on stale reading, got %+v", res)
		}
	})

	t.Run("does not interrupt active turn", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
		w.primary(decide.Observation{State: decide.Active})
		reset := t0.Add(24 * time.Hour)
		saveUsage(t, w, t0.Add(-10*time.Minute), []probe.UsageWindow{
			{Key: "seven_day", Used: 0.95, ResetsAt: &reset},
		})

		res, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.None) {
			t.Fatalf("expected None during active turn, got %+v", res)
		}
		ctl, err := control.Load(w.cfg.Loop.StateDir)
		if err != nil {
			t.Fatalf("control.Load() error = %v", err)
		}
		if ctl.AwaitingUser {
			t.Fatalf("expected no awaiting_user during active turn, got %+v", ctl)
		}
	})

	t.Run("stop and pause win over hold_at", func(t *testing.T) {
		for _, mode := range []string{"stop", "pause"} {
			t.Run(mode, func(t *testing.T) {
				w := newWorld(t, true, false)
				w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
				w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
				w.primary(decide.Observation{State: decide.Idle})
				reset := t0.Add(24 * time.Hour)
				saveUsage(t, w, t0.Add(-10*time.Minute), []probe.UsageWindow{
					{Key: "seven_day", Used: 0.95, ResetsAt: &reset},
				})
				if _, err := control.Update(w.cfg.Loop.StateDir, func(f *control.File) {
					if mode == "stop" {
						f.Stop = true
					} else {
						f.Paused = true
					}
				}); err != nil {
					t.Fatal(err)
				}

				res, err := Tick(context.Background(), w.cfg, w.opts(t0))
				if err != nil {
					t.Fatalf("Tick() error = %v", err)
				}
				if res.Action != string(decide.None) {
					t.Fatalf("%s: expected None, got %+v", mode, res)
				}
				ctl, err := control.Load(w.cfg.Loop.StateDir)
				if err != nil {
					t.Fatalf("control.Load() error = %v", err)
				}
				if ctl.AwaitingUser {
					t.Fatalf("%s: expected no awaiting_user, got %+v", mode, ctl)
				}
			})
		}
	})

	t.Run("dry run never persists a hold", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
		w.primary(decide.Observation{State: decide.Idle})
		reset := t0.Add(24 * time.Hour)
		saveUsage(t, w, t0.Add(-10*time.Minute), []probe.UsageWindow{
			{Key: "seven_day", Used: 0.90, ResetsAt: &reset},
		})
		opts := w.opts(t0)
		opts.DryRun = true

		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.AwaitUser) {
			t.Fatalf("expected DryRun to report await_user, got %+v", res)
		}
		ctl, err := control.Load(w.cfg.Loop.StateDir)
		if err != nil {
			t.Fatalf("control.Load() error = %v", err)
		}
		if ctl.AwaitingUser {
			t.Fatalf("DryRun must not persist awaiting_user, got %+v", ctl)
		}
	})

	t.Run("resumes normal idle wakes after reset or lower fresh reading and explicit resume", func(t *testing.T) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.HoldAt = &config.HoldAtConfig{Window: "seven_day", Share: 0.80}
		w.primary(decide.Observation{State: decide.Idle})
		reset := t0.Add(24 * time.Hour)
		saveUsage(t, w, t0.Add(-10*time.Minute), []probe.UsageWindow{
			{Key: "seven_day", Used: 0.85, ResetsAt: &reset},
		})

		res1, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatalf("Tick 1 error = %v", err)
		}
		if res1.Action != string(decide.AwaitUser) {
			t.Fatalf("Tick 1 = %+v, want await_user", res1)
		}

		t1 := t0.Add(30 * time.Minute)
		nextReset := t1.Add(7 * 24 * time.Hour)
		saveUsage(t, w, t1.Add(-5*time.Minute), []probe.UsageWindow{
			{Key: "seven_day", Used: 0.12, ResetsAt: &nextReset},
		})
		if _, err := control.Update(w.cfg.Loop.StateDir, func(f *control.File) {
			f.AwaitingUser = false
			f.Note = ""
		}); err != nil {
			t.Fatal(err)
		}

		res2, err := Tick(context.Background(), w.cfg, w.opts(t1))
		if err != nil {
			t.Fatalf("Tick 2 error = %v", err)
		}
		if res2.Action != string(decide.Wake) {
			t.Fatalf("Tick 2 after lower fresh reading + resume = %+v, want wake", res2)
		}
	})
}
