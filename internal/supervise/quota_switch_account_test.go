package supervise

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestQuotaSwitchAccountQuotaBridge(t *testing.T) {
	const exampleAccountID = "0123456789abcdef0123456789abcdef"

	setupWorld := func(t *testing.T, switchAt float64, accountID string) *world {
		t.Helper()
		w := newWorld(t, true, true)
		w.cfg.Loop.Probe = config.Probe{Kind: "claude", Model: "example-small"}
		w.cfg.Loop.SwitchAt = switchAt
		w.cfg.Loop.Account = accountID
		w.primary(decide.Observation{State: decide.Idle})
		w.probeOK["claude-other"] = true
		w.probeOK["codex-main"] = true

		reg := &health.Registry{Candidates: map[string]*health.Entry{}}
		reg.Record("claude-other", probe.Result{OK: true, Tier: probe.Scheduled, At: t0.Add(-5 * time.Minute)})
		if err := reg.Save(w.cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}
		return w
	}

	for _, tc := range []struct {
		model string
		move  bool
	}{{"claude-fable-1", true}, {"claude-other", false}, {"claude-fabled", false}, {"", false}} {
		t.Run("scoped week "+tc.model, func(t *testing.T) {
			w := setupWorld(t, 0.85, exampleAccountID)
			w.cfg.Loop.BB.Model = tc.model
			opts := w.opts(t0)
			reset := t0.Add(24 * time.Hour)
			opts.AccountQuota = func(string) (probe.Usage, bool) {
				return probe.Usage{At: t0, Source: probe.UsageSourceClaude, Windows: []probe.UsageWindow{
					{Key: "seven_day", Used: 0.4, ResetsAt: &reset},
					{Key: accounts.ClaudeModelKey("Fable"), Used: 1, ResetsAt: &reset},
					{Key: accounts.ClaudeModelKey("Other"), Used: 0.5, ResetsAt: &reset},
				}}, true
			}
			res, err := Tick(context.Background(), w.cfg, opts)
			if err != nil || (res.Action == string(decide.Handoff)) != tc.move || tc.move && (res.Handoff == nil || res.Handoff.Reason != "quota_threshold") {
				t.Fatalf("model %q: %+v %v", tc.model, res, err)
			}
		})
	}

	t.Run("fresh account quota at or above switch_at triggers Handoff without probe usage", func(t *testing.T) {
		w := setupWorld(t, 0.85, exampleAccountID)
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		calls := 0
		opts.AccountQuota = func(id string) (probe.Usage, bool) {
			calls++
			if id != exampleAccountID {
				t.Fatalf("unexpected accountID %q", id)
			}
			return probe.Usage{
				At:     t0.Add(-10 * time.Minute),
				Source: probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{
					{Key: "five_hour", Used: 0.90, ResetsAt: &reset},
				},
			}, true
		}

		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if calls == 0 {
			t.Fatal("expected AccountQuota callback to be consulted")
		}
		if res.Action != string(decide.Handoff) || res.Handoff == nil || res.Handoff.To != "claude-other" || res.Handoff.Reason != "quota_threshold" {
			t.Fatalf("Tick() = %+v (handoff=%+v), want quota_threshold handoff to claude-other", res, res.Handoff)
		}
		st := loadState(t, w)
		if st.ActiveTarget != "claude-other" || !st.PrimaryResetsAt.Equal(reset) {
			t.Fatalf("unexpected state after handoff: %+v", st)
		}
	})

	t.Run("fresh account quota below switch_at stays on primary", func(t *testing.T) {
		w := setupWorld(t, 0.85, exampleAccountID)
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
		opts.AccountQuota = func(string) (probe.Usage, bool) {
			return probe.Usage{
				At:      t0.Add(-10 * time.Minute),
				Source:  probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.72, ResetsAt: &reset}},
			}, true
		}

		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Wake) {
			t.Fatalf("expected Wake below threshold, got %+v", res)
		}
		if loadState(t, w).Target() != state.Primary {
			t.Fatal("expected primary to stay active")
		}
	})

	t.Run("stale, future, unavailable, ended, malformed, and mismatched-provider account quota fail closed", func(t *testing.T) {
		past := t0.Add(-time.Minute)
		future := t0.Add(3 * time.Hour)

		cases := []struct {
			name   string
			source func(string) (probe.Usage, bool)
		}{
			{
				name:   "unavailable",
				source: func(string) (probe.Usage, bool) { return probe.Usage{}, false },
			},
			{
				name: "stale past probe TTL",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:      t0.Add(-7 * time.Hour),
						Source:  probe.UsageSourceClaude,
						Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &future}},
					}, true
				},
			},
			{
				name: "future timestamp",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:      t0.Add(2 * time.Minute),
						Source:  probe.UsageSourceClaude,
						Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &future}},
					}, true
				},
			},
			{
				name: "zero timestamp",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						Source:  probe.UsageSourceClaude,
						Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &future}},
					}, true
				},
			},
			{
				name: "ended window ignored",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:      t0.Add(-5 * time.Minute),
						Source:  probe.UsageSourceClaude,
						Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.99, ResetsAt: &past}},
					}, true
				},
			},
			{
				name: "malformed NaN and out-of-range windows ignored",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:     t0.Add(-5 * time.Minute),
						Source: probe.UsageSourceClaude,
						Windows: []probe.UsageWindow{
							{Key: "bad_nan", Used: math.NaN(), ResetsAt: &future},
							{Key: "bad_high", Used: 1.5, ResetsAt: &future},
							{Key: "bad_neg", Used: -0.2, ResetsAt: &future},
						},
					}, true
				},
			},
			{
				name: "mismatched provider source fails closed",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:      t0.Add(-5 * time.Minute),
						Source:  probe.UsageSourceCodex,
						Windows: []probe.UsageWindow{{Key: "primary", Used: 0.99, ResetsAt: &future}},
					}, true
				},
			},
			{
				name: "empty provider source fails closed",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:      t0.Add(-5 * time.Minute),
						Source:  "",
						Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.99, ResetsAt: &future}},
					}, true
				},
			},
			{
				name: "unrecognized provider source fails closed",
				source: func(string) (probe.Usage, bool) {
					return probe.Usage{
						At:      t0.Add(-5 * time.Minute),
						Source:  "antigravity_quota",
						Windows: []probe.UsageWindow{{Key: "gemini-5h", Used: 0.99, ResetsAt: &future}},
					}, true
				},
			},
		}

		if accountQuotaMatchesProvider("", probe.UsageSourceClaude) ||
			accountQuotaMatchesProvider("claude-code", "") ||
			accountQuotaMatchesProvider("claude-code", "unknown_source") ||
			accountQuotaMatchesProvider("antigravity", probe.UsageSourceClaude) ||
			!accountQuotaMatchesProvider("claude-code", probe.UsageSourceClaude) ||
			!accountQuotaMatchesProvider("codex", probe.UsageSourceCodex) {
			t.Fatal("accountQuotaMatchesProvider must only allow explicit claude-code/codex pairs")
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				w := setupWorld(t, 0.85, exampleAccountID)
				opts := w.opts(t0)
				opts.AccountQuota = tc.source
				res, err := Tick(context.Background(), w.cfg, opts)
				if err != nil {
					t.Fatalf("Tick() error = %v", err)
				}
				if res.Action != string(decide.Wake) {
					t.Fatalf("expected Wake (fail closed), got %+v", res)
				}
				if loadState(t, w).Target() != state.Primary {
					t.Fatal("expected primary target to remain active")
				}
			})
		}
	})

	t.Run("does not query AccountQuota when candidate has no account ID", func(t *testing.T) {
		w := setupWorld(t, 0.85, "")
		opts := w.opts(t0)
		called := false
		opts.AccountQuota = func(string) (probe.Usage, bool) {
			called = true
			return probe.Usage{}, false
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if called {
			t.Fatal("AccountQuota must not be called when cand.Account is empty")
		}
		if res.Action != string(decide.Wake) {
			t.Fatalf("expected Wake, got %+v", res)
		}
	})

	t.Run("fresher account quota supersedes older probe usage and fresher probe wins over older account quota", func(t *testing.T) {
		reset := t0.Add(4 * time.Hour)

		w1 := setupWorld(t, 0.85, exampleAccountID)
		reg1, err := health.Load(w1.cfg.Loop.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		id1 := probe.UsageIdentity(w1.cfg.Loop.PrimaryCandidate())
		reg1.Record("primary", probe.Result{
			OK: true, Tier: probe.Scheduled, At: t0.Add(-2 * time.Hour), UsageIdentity: id1,
			Usage: &probe.Usage{
				At: t0.Add(-2 * time.Hour), Source: probe.UsageSourceClaude, Identity: id1,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.40, ResetsAt: &reset}},
			},
		})
		if err := reg1.Save(w1.cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}
		opts1 := w1.opts(t0)
		opts1.AccountQuota = func(string) (probe.Usage, bool) {
			return probe.Usage{
				At: t0.Add(-5 * time.Minute), Source: probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.92, ResetsAt: &reset}},
			}, true
		}
		res1, err := Tick(context.Background(), w1.cfg, opts1)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res1.Action != string(decide.Handoff) || res1.Handoff == nil || res1.Handoff.Reason != "quota_threshold" {
			t.Fatalf("expected fresher account quota to trigger handoff, got %+v", res1)
		}

		w2 := setupWorld(t, 0.85, exampleAccountID)
		reg2, err := health.Load(w2.cfg.Loop.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		id2 := probe.UsageIdentity(w2.cfg.Loop.PrimaryCandidate())
		reg2.Record("primary", probe.Result{
			OK: true, Tier: probe.Scheduled, At: t0.Add(-2 * time.Minute), UsageIdentity: id2,
			Usage: &probe.Usage{
				At: t0.Add(-2 * time.Minute), Source: probe.UsageSourceClaude, Identity: id2,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.40, ResetsAt: &reset}},
			},
		})
		if err := reg2.Save(w2.cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}
		opts2 := w2.opts(t0)
		opts2.AccountQuota = func(string) (probe.Usage, bool) {
			return probe.Usage{
				At: t0.Add(-30 * time.Minute), Source: probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.92, ResetsAt: &reset}},
			}, true
		}
		res2, err := Tick(context.Background(), w2.cfg, opts2)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res2.Action != string(decide.Wake) {
			t.Fatalf("expected fresher probe usage to win and keep Wake, got %+v", res2)
		}
	})

	t.Run("active fallback candidate bridges saved account quota for its own switch_at", func(t *testing.T) {
		w := setupWorld(t, 0, "")
		w.cfg.FallbackSet.Redundancy.MinHealthy = 1
		found := false
		for i := range w.cfg.FallbackSet.Candidates {
			if w.cfg.FallbackSet.Candidates[i].ID == "claude-other" {
				w.cfg.FallbackSet.Candidates[i].Account = exampleAccountID
				w.cfg.FallbackSet.Candidates[i].SwitchAt = 0.80
				found = true
			}
		}
		if !found {
			t.Fatal("claude-other candidate not found in fixture")
		}

		st, err := state.Load(w.cfg.Loop.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		st.ActiveTarget = "claude-other"
		st.TargetSetBy = state.SetByHandoff
		if err := state.Save(w.cfg.Loop.StateDir, st); err != nil {
			t.Fatal(err)
		}
		reg, err := health.Load(w.cfg.Loop.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		reg.Record("codex-main", probe.Result{OK: true, Tier: probe.Scheduled, At: t0.Add(-5 * time.Minute)})
		if err := reg.Save(w.cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}
		w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}

		reset := t0.Add(2 * time.Hour)
		opts := w.opts(t0)
		opts.AccountQuota = func(id string) (probe.Usage, bool) {
			if id != exampleAccountID {
				return probe.Usage{}, false
			}
			return probe.Usage{
				At:      t0.Add(-3 * time.Minute),
				Source:  probe.UsageSourceClaude,
				Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.85, ResetsAt: &reset}},
			}, true
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		if res.Action != string(decide.Handoff) || res.Handoff == nil || res.Handoff.From != "claude-other" || res.Handoff.To != "codex-main" {
			t.Fatalf("expected fallback quota_threshold handoff to codex-main, got %+v (handoff=%+v)", res, res.Handoff)
		}
	})

	t.Run("pause wins over account quota switch_at and invokes no provider probes", func(t *testing.T) {
		w := setupWorld(t, 0.85, exampleAccountID)
		ctl, err := control.Load(w.cfg.Loop.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		ctl.Paused = true
		if err := control.Save(w.cfg.Loop.StateDir, ctl); err != nil {
			t.Fatal(err)
		}
		reset := t0.Add(3 * time.Hour)
		opts := w.opts(t0)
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
		if res.Action != string(decide.None) || len(w.probes) != 0 {
			t.Fatalf("expected paused loop to do nothing with zero probes, got action=%s probes=%v", res.Action, w.probes)
		}
	})
}

func TestClaudeModelWeekDecisionWords(t *testing.T) {
	key := accounts.ClaudeModelKey("Fable")
	loop := config.Loop{Agent: config.Agent{Provider: "claude-code", Account: "example", BB: &config.BB{Model: "claude-fable-1"}}, SwitchAt: 0.85, HoldAt: &config.HoldAtConfig{Share: 0.85}}
	check := tick{loop: loop, cfg: &config.Config{Loop: loop}, now: t0, opts: Options{
		AccountQuota: func(string) (probe.Usage, bool) {
			return probe.Usage{Source: probe.UsageSourceClaude, At: t0, Windows: []probe.UsageWindow{{Key: key, Used: 1}}}, true
		},
		AccountReserve: func(string) (int, bool) { return 15, true },
	}}
	for _, kind := range []string{"switch", "reserve", "hold", "named hold"} {
		t.Run(kind, func(t *testing.T) {
			in := decide.Input{Control: decide.Control{Enabled: true}, InWindow: true, Obs: decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}}
			want := decide.Handoff
			var gotKey string
			switch kind {
			case "switch":
				in.Failover.Available = true
				in.QuotaSwitch, _ = check.quotaSwitchInput(state.Primary)
				gotKey = in.QuotaSwitch.Window
			case "reserve":
				in.Failover.Available = true
				in.PersonalReserve, _ = check.personalReserveInput(state.Primary, in.Obs, in.Control)
				gotKey = in.PersonalReserve.Window
			default:
				want = decide.AwaitUser
				if kind == "named hold" {
					check.loop.HoldAt.Window = key
				}
				in.HoldAt = check.quotaHoldInput(state.Primary)
				gotKey = in.HoldAt.MatchedWindow
			}
			got := decide.Decide(in)
			if gotKey != key || got.Action != want || !strings.Contains(got.Reason, "Fable week") || strings.Contains(got.Reason, key) {
				t.Errorf("key %q, decision %s: %s", gotKey, got.Action, got.Reason)
			}
		})
	}
}
