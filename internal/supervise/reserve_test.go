package supervise

import (
	"context"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestPersonalReserveStepOffAndHysteresis(t *testing.T) {
	const (
		acctA = "0123456789abcdef0123456789abcdef"
		acctB = "fedcba9876543210fedcba9876543210"
		acctC = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)

	setupWorld := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t, true, true)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.Account = acctA
		w.cfg.Loop.SwitchBack = returnPolicy()
		w.primary(decide.Observation{State: decide.Idle})
		w.probeOK["primary"] = true
		w.probeOK["claude-other"] = true
		w.probeOK["codex-main"] = true
		for i := range w.cfg.FallbackSet.Candidates {
			switch w.cfg.FallbackSet.Candidates[i].ID {
			case "claude-other":
				w.cfg.FallbackSet.Candidates[i].Account = acctB
			case "codex-main":
				w.cfg.FallbackSet.Candidates[i].Account = acctC
			}
		}
		reg := &health.Registry{Candidates: map[string]*health.Entry{}}
		reg.Record("claude-other", probe.Result{OK: true, Tier: probe.Scheduled, At: t0.Add(-5 * time.Minute)})
		reg.Record("codex-main", probe.Result{OK: true, Tier: probe.Scheduled, At: t0.Add(-5 * time.Minute)})
		if err := reg.Save(w.cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}
		return w
	}

	t.Run("same-account timing step-down runs first, then pre-limit handoff at floor", func(t *testing.T) {
		w := newWorld(t, true, true)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.Account = acctA
		w.cfg.Loop.BB = &config.BB{Thread: "thr_example_primary", Model: "example-main", Reasoning: "high"}
		w.cfg.Loop.Adapter = "bb"
		w.cfg.Loop.Timing = &config.Timing{
			Enabled:       true,
			Windows:       []string{"five_hour", "seven_day"},
			NearReset:     config.Duration{Duration: time.Hour},
			Steps:         []string{"claude-cheap", "primary"},
			Ceiling:       "primary",
			UnusedAtLeast: 0.30,
			DownAt:        0.95,
			MinOnStep:     config.Duration{Duration: 30 * time.Minute},
		}
		w.cfg.FallbackSet.Redundancy.MinHealthy = 1
		w.cfg.FallbackSet.Candidates = append([]config.Candidate{{
			ID: "claude-cheap",
			Agent: config.Agent{
				Adapter:  "bb",
				Provider: "claude-code",
				Group:    w.cfg.Loop.Group,
				BB:       &config.BB{Thread: "thr_example_primary", Model: "example-cheap", Reasoning: "low"},
			},
			Probe: config.Probe{Kind: "claude", Model: "example-cheap"},
		}}, w.cfg.FallbackSet.Candidates...)
		for i := range w.cfg.FallbackSet.Candidates {
			if w.cfg.FallbackSet.Candidates[i].ID == "codex-main" {
				w.cfg.FallbackSet.Candidates[i].Account = acctC
			}
		}
		w.primary(decide.Observation{State: decide.Idle})
		w.adapters["claude-cheap"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
		w.probeOK["codex-main"] = true

		reg := &health.Registry{Candidates: map[string]*health.Entry{}}
		reg.Record("codex-main", probe.Result{OK: true, Tier: probe.Scheduled, At: t0.Add(-5 * time.Minute)})
		if err := reg.Save(w.cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}

		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountReserve = func(id string) (int, bool) {
			if id == acctA || id == acctC {
				return 20, true
			}
			return 0, false
		}
		opts.AccountQuota = func(id string) (probe.Usage, bool) {
			switch id {
			case acctA:
				return probe.Usage{
					At:      t0.Add(-5 * time.Minute),
					Source:  probe.UsageSourceClaude,
					Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.82, ResetsAt: &reset}},
				}, true
			case acctC:
				return probe.Usage{
					At:      t0.Add(-5 * time.Minute),
					Source:  probe.UsageSourceCodex,
					Windows: []probe.UsageWindow{{Key: "primary", Used: 0.30, ResetsAt: &reset}},
				}, true
			default:
				return probe.Usage{}, false
			}
		}

		res1, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick 1 error = %v", err)
		}
		if res1.Action != string(decide.Wake) || res1.Timing == nil || res1.Timing.Action != "down" || res1.Timing.To != "claude-cheap" || res1.Target != "claude-cheap" {
			t.Fatalf("Tick 1 expected same-account timing step-down to claude-cheap, got %+v (timing=%+v)", res1, res1.Timing)
		}
		if res1.Handoff != nil {
			t.Fatalf("Tick 1 must not hand off before same-account step-down, got handoff=%+v", res1.Handoff)
		}

		opts2 := w.opts(t0.Add(5 * time.Minute))
		opts2.AccountReserve = opts.AccountReserve
		opts2.AccountQuota = opts.AccountQuota
		res2, err := Tick(context.Background(), w.cfg, opts2)
		if err != nil {
			t.Fatalf("Tick 2 error = %v", err)
		}
		if res2.Action != string(decide.Handoff) || res2.Handoff == nil || res2.Handoff.To != "codex-main" || res2.Handoff.Reason != "personal_reserve" {
			t.Fatalf("Tick 2 expected personal_reserve handoff to codex-main at floor, got %+v (handoff=%+v)", res2, res2.Handoff)
		}
		st := loadState(t, w)
		if st.Target() != "codex-main" || !st.PrimaryResetsAt.Equal(reset) {
			t.Fatalf("unexpected state after floor handoff: %+v", st)
		}
	})

	t.Run("skips destination candidate at or past its own reserve and picks next eligible route", func(t *testing.T) {
		w := setupWorld(t)
		shortReset := t0.Add(2 * time.Hour)
		weekReset := t0.Add(7 * 24 * time.Hour)
		opts := w.opts(t0)
		opts.AccountReserve = func(id string) (int, bool) {
			return 20, true
		}
		opts.AccountQuota = func(id string) (probe.Usage, bool) {
			switch id {
			case acctA:
				return probe.Usage{
					At:     t0.Add(-5 * time.Minute),
					Source: probe.UsageSourceClaude,
					Windows: []probe.UsageWindow{
						{Key: "five_hour", Used: 0.90, ResetsAt: &shortReset},
						{Key: "seven_day", Used: 0.82, ResetsAt: &weekReset},
					},
				}, true
			case acctB:
				return probe.Usage{
					At:      t0.Add(-5 * time.Minute),
					Source:  probe.UsageSourceClaude,
					Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.85, ResetsAt: &shortReset}},
				}, true
			case acctC:
				return probe.Usage{
					At:      t0.Add(-5 * time.Minute),
					Source:  probe.UsageSourceCodex,
					Windows: []probe.UsageWindow{{Key: "primary", Used: 0.40, ResetsAt: &shortReset}},
				}, true
			default:
				return probe.Usage{}, false
			}
		}

		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Handoff) || res.Handoff == nil || res.Handoff.To != "codex-main" || res.Handoff.Reason != "personal_reserve" {
			t.Fatalf("expected personal_reserve handoff to codex-main, got %+v (handoff=%+v)", res, res.Handoff)
		}
		if probeCount(w.probes, "claude-other:exact") != 0 {
			t.Fatalf("expected claude-other to be skipped without exact probe, probes=%v", w.probes)
		}
		st := loadState(t, w)
		if !st.PrimaryResetsAt.Equal(weekReset) {
			t.Fatalf("PrimaryResetsAt = %s, want latest breached reset %s", st.PrimaryResetsAt, weekReset)
		}
	})

	t.Run("no eligible fallback above reserve stays on current route", func(t *testing.T) {
		w := setupWorld(t)
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountReserve = func(string) (int, bool) { return 20, true }
		opts.AccountQuota = func(id string) (probe.Usage, bool) {
			src := probe.UsageSourceClaude
			if id == acctC {
				src = probe.UsageSourceCodex
			}
			return probe.Usage{
				At:      t0.Add(-5 * time.Minute),
				Source:  src,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.85, ResetsAt: &reset}},
			}, true
		}

		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Wake) || loadState(t, w).Target() != state.Primary {
			t.Fatalf("expected Wake staying on primary when all fallbacks breached reserve, got %+v", res)
		}
	})

	t.Run("effective reserve honors max(account_reserve, loop.timing.reserve)", func(t *testing.T) {
		w := setupWorld(t)
		w.cfg.Loop.Timing = &config.Timing{Enabled: true, Reserve: 0.25}
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountReserve = func(id string) (int, bool) {
			if id == acctA {
				return 15, true
			}
			return 0, false
		}
		opts.AccountQuota = func(id string) (probe.Usage, bool) {
			if id == acctA {
				return probe.Usage{
					At:      t0.Add(-5 * time.Minute),
					Source:  probe.UsageSourceClaude,
					Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.76, ResetsAt: &reset}},
				}, true
			}
			return probe.Usage{}, false
		}

		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Handoff) || res.Handoff == nil || res.Handoff.Reason != "personal_reserve" {
			t.Fatalf("expected personal_reserve handoff at 76%% with max(15%%, 25%%)=25%% reserve, got %+v", res)
		}
	})

	t.Run("return to primary requires +5 percent hysteresis above reserve", func(t *testing.T) {
		w := setupWorld(t)
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		acctAUsed := 0.85
		acctAReadAt := t0.Add(-5 * time.Minute)
		opts.AccountReserve = func(id string) (int, bool) {
			if id == acctA {
				return 20, true
			}
			return 0, false
		}
		opts.AccountQuota = func(id string) (probe.Usage, bool) {
			if id == acctA {
				return probe.Usage{
					At:      acctAReadAt,
					Source:  probe.UsageSourceClaude,
					Windows: []probe.UsageWindow{{Key: "five_hour", Used: acctAUsed, ResetsAt: &reset}},
				}, true
			}
			return probe.Usage{}, false
		}

		res1, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick 1 error = %v", err)
		}
		if res1.Action != string(decide.Handoff) || res1.Target != "claude-other" {
			t.Fatalf("Tick 1 expected handoff to claude-other, got %+v", res1)
		}
		w.adapters["claude-other"].obs = decide.Observation{State: decide.Idle}

		acctAUsed = 0.78
		acctAReadAt = t0.Add(35 * time.Minute)
		opts2 := w.opts(t0.Add(40 * time.Minute))
		opts2.AccountReserve = opts.AccountReserve
		opts2.AccountQuota = opts.AccountQuota
		res2, err := Tick(context.Background(), w.cfg, opts2)
		if err != nil {
			t.Fatalf("Tick 2 error = %v", err)
		}
		if res2.Action == string(decide.SwitchBack) || loadState(t, w).Target() != "claude-other" {
			t.Fatalf("must not switch back at 78%% (inside +5%% hysteresis band), got %+v", res2)
		}

		acctAUsed = 0.75
		acctAReadAt = t0.Add(45 * time.Minute)
		opts3 := w.opts(t0.Add(50 * time.Minute))
		opts3.AccountReserve = opts.AccountReserve
		opts3.AccountQuota = opts.AccountQuota
		res3, err := Tick(context.Background(), w.cfg, opts3)
		if err != nil {
			t.Fatalf("Tick 3 error = %v", err)
		}
		if res3.Action != string(decide.SwitchBack) || loadState(t, w).Target() != state.Primary {
			t.Fatalf("expected SwitchBack at 75%% (+5%% hysteresis cleared), got %+v", res3)
		}
	})

	t.Run("failing control: active turn never interrupted mid-turn by reserve breach", func(t *testing.T) {
		w := setupWorld(t)
		w.primary(decide.Observation{State: decide.Active})
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountReserve = func(string) (int, bool) { return 20, true }
		opts.AccountQuota = func(string) (probe.Usage, bool) {
			return probe.Usage{
				At:      t0.Add(-5 * time.Minute),
				Source:  probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &reset}},
			}, true
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.None) || loadState(t, w).Target() != state.Primary {
			t.Fatalf("expected active turn to stay untouched, got %+v", res)
		}
	})

	t.Run("failing control: paused and awaiting-user holds never bypassed by reserve breach", func(t *testing.T) {
		for _, mode := range []string{"paused", "awaiting_user"} {
			t.Run(mode, func(t *testing.T) {
				w := setupWorld(t)
				ctl, err := control.Load(w.cfg.Loop.StateDir)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "paused" {
					ctl.Paused = true
				} else {
					ctl.AwaitingUser = true
				}
				if err := control.Save(w.cfg.Loop.StateDir, ctl); err != nil {
					t.Fatal(err)
				}
				reset := t0.Add(3 * time.Hour)
				opts := w.opts(t0)
				opts.AccountReserve = func(string) (int, bool) { return 20, true }
				opts.AccountQuota = func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:      t0.Add(-5 * time.Minute),
						Source:  probe.UsageSourceClaude,
						Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &reset}},
					}, true
				}
				res, err := Tick(context.Background(), w.cfg, opts)
				if err != nil {
					t.Fatalf("Tick() error = %v", err)
				}
				if res.Action != string(decide.None) || len(w.probes) != 0 || loadState(t, w).Target() != state.Primary {
					t.Fatalf("hold %s must win with zero probes, got action=%s probes=%v", mode, res.Action, w.probes)
				}
			})
		}
	})

	t.Run("failing control: restricted error holds and never routes around provider safeguards", func(t *testing.T) {
		w := setupWorld(t)
		w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRestricted})
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountReserve = func(string) (int, bool) { return 20, true }
		opts.AccountQuota = func(string) (probe.Usage, bool) {
			return probe.Usage{
				At:      t0.Add(-5 * time.Minute),
				Source:  probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &reset}},
			}, true
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.AwaitUser) || loadState(t, w).Target() != state.Primary {
			t.Fatalf("expected AwaitUser on restricted error, got %+v", res)
		}
	})

	t.Run("failing control: stale reading never triggers reserve handoff", func(t *testing.T) {
		w := setupWorld(t)
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountReserve = func(string) (int, bool) { return 20, true }
		opts.AccountQuota = func(string) (probe.Usage, bool) {
			return probe.Usage{
				At:      t0.Add(-7 * time.Hour),
				Source:  probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &reset}},
			}, true
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Wake) || loadState(t, w).Target() != state.Primary {
			t.Fatalf("expected Wake on stale reading, got %+v", res)
		}
	})
}
