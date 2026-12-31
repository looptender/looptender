package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type limitsStandIn struct {
	obs  decide.Observation
	sent int
}

func (a *limitsStandIn) Name() string { return "stand-in" }
func (a *limitsStandIn) Observe(context.Context) (decide.Observation, error) {
	return a.obs, nil
}
func (a *limitsStandIn) Send(context.Context, string, adapter.Mode) error { a.sent++; return nil }
func (a *limitsStandIn) Stop(context.Context) error                       { return nil }
func (a *limitsStandIn) CapTurn(float64)                                  {}
func (a *limitsStandIn) LastTurn() (string, bool) {
	return fmt.Sprintf("example-turn-%d", a.sent), true
}
func (a *limitsStandIn) LatestTurnSpend() (adapter.TurnSpend, bool) {
	return adapter.TurnSpend{}, false
}

type limitsThreads struct{ started int }

func (f *limitsThreads) PlaceOf(context.Context, string) (bb.Place, error) {
	return bb.Place{Project: "proj_example", Environment: "env_example"}, nil
}
func (f *limitsThreads) FindByTitle(context.Context, bb.Place, string) ([]string, error) {
	return nil, nil
}
func (f *limitsThreads) Spawn(context.Context, bb.SpawnRequest) (string, error) {
	f.started++
	return "thr_example_new", nil
}
func (f *limitsThreads) ListChildren(context.Context, string) ([]bb.ListedChild, error) {
	return nil, nil
}
func (f *limitsThreads) SetParent(context.Context, string, string) error { return nil }

type limitsChecked struct {
	moved string
	kind  decide.AtLimitKind
}

func (w *limitsTestWorld) check(t *testing.T, name string, l limitPlanLoop, turn decide.Observation, fails ...string) limitsChecked {
	t.Helper()
	cfg := *w.cfgs[name]
	turn.State, turn.ErrorClass = decide.Error, decide.ErrRateLimit
	if turn.ResetsAt.IsZero() && !turn.ResetUnknown {
		turn.ResetsAt = w.now.Add(48 * time.Hour)
	}
	made := map[string]*limitsStandIn{}
	threads := &limitsThreads{}
	run := func(now time.Time) supervise.Result {
		res, err := supervise.Tick(context.Background(), &cfg, supervise.Options{Now: now, SessionDir: filepath.Join(w.root, "sessions"), RegistryDir: w.registry,
			InboxDir: filepath.Join(w.root, "inbox"), MessagesDir: filepath.Join(w.root, "messages"), ProviderRestrictionsDir: filepath.Join(w.root, "accounts"),
			AccountQuota: tickAccountQuota, AccountReserve: tickAccountReserve,
			NewAdapter: func(_ config.Agent, _, target string) (adapter.Adapter, error) {
				if made[target] == nil {
					made[target] = &limitsStandIn{obs: turn}
				}
				return made[target], nil
			},
			Probe: func(_ context.Context, c config.Candidate, _ probe.Tier, _ time.Duration) probe.Result {
				if slices.Contains(fails, c.ID) {
					return probe.Result{ErrorClass: "rate_limit"}
				}
				return probe.Result{OK: true}
			},
			Online:      func(context.Context) bool { return true },
			Fingerprint: func([]string) (string, error) { return "example", nil },
			Threads:     func(string) supervise.ThreadCreator { return threads },
		})
		if err != nil {
			t.Fatalf("check: %v", err)
		}
		return res
	}
	res := run(w.now)
	if res.Handoff != nil && res.Handoff.To != "" {
		return limitsChecked{moved: res.Handoff.To, kind: decide.AtLimitNext}
	}
	for at := w.now.Add(20 * time.Minute); res.Action == string(decide.Reprompt) && at.Before(w.now.Add(3*time.Hour)); at = at.Add(20 * time.Minute) {
		if res = run(at); res.Handoff != nil && res.Handoff.To != "" {
			return limitsChecked{moved: res.Handoff.To, kind: decide.AtLimitNext}
		}
	}
	switch {
	case res.Action == string(decide.AwaitUser):
		return limitsChecked{kind: decide.AtLimitHolds}
	case res.Action != string(decide.None):
		t.Fatalf("the check did %s: %s", res.Action, res.Reason)
	case slices.Contains([]string{"paused", "awaiting user"}, res.Reason), res.Reason == decide.PersonInSessionReason:
		return limitsChecked{kind: decide.AtLimitHeld}
	case slices.Contains([]string{"disabled", "completed"}, res.Reason), strings.HasPrefix(res.Reason, "stop"):
		return limitsChecked{kind: decide.AtLimitStopped}
	}
	return limitsChecked{kind: decide.AtLimitWaits}
}

func limitsDisagree(l limitPlanLoop, got limitsChecked) string {
	next := ""
	for _, s := range l.Steps {
		if s.Next {
			next = s.RouteID
		}
		if s.Ready && l.Outcome != string(decide.AtLimitNext) {
			return "step " + s.RouteID + " is called ready but nothing would move"
		}
	}
	if l.Outcome != string(got.kind) || next != got.moved {
		return fmt.Sprintf("the plan says %s %s, the check did %s %s", l.Outcome, next, got.kind, got.moved)
	}
	return ""
}

const limitsCompareBB = limitsTestOwn + `  - id: codex-other
    provider: codex
    adapter: bb
    group: codex-b
    bb: {thread: thr_example_other, model: gpt-5.3-codex, cli: CLI}
`

const limitsCompareMetered = `version: 1
candidates:
  - id: claude-gateway
    provider: claude-code
    adapter: claude
    group: example-gateway
    billing: metered
    claude: {cli: CLI, workdir: WORKDIR, model: claude-sonnet-5-5, permission_mode: acceptEdits, env: {CLAUDE_CONFIG_DIR: ACCOUNT_DIR}}
  - id: codex-headless
    provider: codex
    adapter: codex
    group: codex-a
    codex: {cli: CLI, workdir: WORKDIR, model: gpt-5.3-codex}
`

const limitsCompareAllow = "  metered:\n    daily_ceiling_usd: 10\n    allow:\n      - {route: claude-gateway, daily_ceiling_usd: 5}\n"

type limitsCase struct {
	name   string
	bb     bool
	alone  bool
	base   func(*limitsTestWorld, *limitsTestLoop)
	change func(*limitsTestWorld, *limitsTestLoop)
	after  func(*testing.T, *limitsTestWorld, string)
	turn   func(*limitsTestWorld) decide.Observation
	want   decide.AtLimitKind
	next   string
	gap    string
	says   string
}

func limitsApprove(t *testing.T, w *limitsTestWorld, name string) {
	t.Helper()
	path, err := config.MeteredApprovalsPath()
	if err != nil {
		t.Fatal(err)
	}
	a := config.MeteredApproval{Loop: name, DailyCeilingUSD: 10, By: "person", At: w.now, Routes: map[string]config.MeteredRouteApproval{"claude-gateway": {DailyCeilingUSD: 5, AccountDir: w.acctDir}}}
	if err := config.ApproveMetered(path, w.cfgs[name].Loop.StateDir, a, 0); err != nil {
		t.Fatal(err)
	}
}

func limitsMeteredBase(w *limitsTestWorld, l *limitsTestLoop) {
	_ = os.WriteFile(filepath.Join(w.acctDir, "settings.json"), []byte(`{"apiKeyHelper":"/bin/echo example","env":{"ANTHROPIC_BASE_URL":"https://gateway.example.com/api"}}`), 0o600)
	l.own, l.extra, l.health = limitsCompareMetered, limitsCompareAllow, w.passed("codex-headless")
}

func limitsCompareCases() []limitsCase {
	restrict := func(provider string) func(*testing.T, *limitsTestWorld, string) {
		return func(t *testing.T, w *limitsTestWorld, _ string) {
			if err := accounts.RecordProviderRestriction(filepath.Join(w.root, "accounts"), accounts.ProviderRestriction{Provider: provider, RecordedAt: w.now.Add(-time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	both := func(c limitsCase) []limitsCase {
		headless := c
		c.bb = true
		c.name, headless.name = "BB: "+c.name, "headless: "+c.name
		return []limitsCase{c, headless}
	}
	extra := func(text string) func(*limitsTestWorld, *limitsTestLoop) {
		return func(_ *limitsTestWorld, l *limitsTestLoop) { l.extra += text }
	}
	controls := func(f func(*control.File)) func(*limitsTestWorld, *limitsTestLoop) {
		return func(_ *limitsTestWorld, l *limitsTestLoop) { f(&l.control) }
	}
	quiet := func(changed time.Duration) func(*testing.T, *limitsTestWorld, string) {
		return func(t *testing.T, w *limitsTestWorld, name string) {
			limitsWriteJSON(t, filepath.Join(w.stateDir(name), state.ProgressName), state.Progress{Version: 1, Sources: state.ProgressSources(w.cfgs[name].Loop.Progress.Repositories),
				Fingerprint: "example", ChangedAt: w.now.Add(-changed), ObservedAt: w.now.Add(-2 * time.Minute)})
		}
	}
	hour := func(w *limitsTestWorld, l *limitsTestLoop) {
		l.extra += "  limits:\n    no_progress_timeout: 1h\n  progress:\n    repositories: [" + w.project + "]\n"
	}
	cases := []limitsCase{
		{name: "BB: the first step's last check was cut short", bb: true, want: decide.AtLimitNext, next: "codex-other", says: "step 1 is tried later (its last check was cut short), and Codex",
			change: func(_ *limitsTestWorld, l *limitsTestLoop) { l.state.ExactCut = map[string]int{"codex-new": 1} }},
		{name: "BB: the last new conversation was too recent", bb: true, next: "codex-other", want: decide.AtLimitNext, says: "too soon after the last new conversation",
			change: func(w *limitsTestWorld, l *limitsTestLoop) {
				l.state.NewThreadsCreated, l.state.LastNewThreadAt = 1, w.now.Add(-20*time.Minute)
			}},
		{name: "BB: the only step is too soon", bb: true, alone: true, want: decide.AtLimitWaits,
			change: func(w *limitsTestWorld, l *limitsTestLoop) {
				l.state.NewThreadsCreated, l.state.LastNewThreadAt = 1, w.now.Add(-20*time.Minute)
			}},
		{name: "BB: new conversations used up", bb: true, alone: true, want: decide.AtLimitHolds, gap: limitsGapCapSpent,
			change: func(_ *limitsTestWorld, l *limitsTestLoop) { l.state.NewThreadsCreated = 3 }},
		{name: "BB: a new conversation is unconfirmed", bb: true, want: decide.AtLimitHolds, gap: limitsGapUnconfirmed,
			change: func(_ *limitsTestWorld, l *limitsTestLoop) {
				l.state.NewThreadIntent = &state.NewThreadIntent{Candidate: "codex-new", Title: "example", From: state.Primary}
			}},
		{name: "headless: a pay-per-use step nobody approved", base: limitsMeteredBase, want: decide.AtLimitNext, next: "codex-headless", gap: limitsGapPayPerUse, says: "paid by use, and held back",
			after: func(*testing.T, *limitsTestWorld, string) {}},
		{name: "headless: a pay-per-use step over the day's ceiling", base: limitsMeteredBase, want: decide.AtLimitNext, next: "codex-headless", gap: limitsGapPayPerUse,
			after: func(t *testing.T, w *limitsTestWorld, name string) {
				limitsApprove(t, w, name)
				spent := 5.0
				if _, err := spendlog.Update(w.stateDir(name), func(f *spendlog.File) error {
					f.Turns = append(f.Turns, spendlog.Turn{ID: "example-turn", Route: "claude-gateway", At: w.now.Add(-time.Hour), CostUSD: &spent, Counted: decide.CountedVersionNotChecked})
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}},
	}
	for _, c := range []limitsCase{
		{name: "one of two needed providers is restricted", want: decide.AtLimitWaits, gap: limitsGapTooFewReady,
			base: func(_ *limitsTestWorld, l *limitsTestLoop) {
				l.own = strings.Replace(l.own, "version: 1\n", "version: 1\nredundancy: {min_healthy: 2}\n", 1)
				l.own = strings.Replace(l.own, "group: codex-b\n", "group: claude-other\n", 1)
				l.own = strings.Replace(l.own, "  - id: codex-other\n    provider: codex\n", "  - id: codex-other\n    provider: claude-code\n", 1)
				l.own = strings.Replace(l.own, "thr_example_other, model: gpt-5.3-codex", "thr_example_other, model: claude-sonnet-5-5", 1)
			}, after: restrict("codex")},
		{name: "the current provider is restricted", want: decide.AtLimitHolds, gap: limitsGapCurrentHeld, after: restrict("claude-code")},
		{name: "outside its working hours", want: decide.AtLimitWaits, gap: limitsGapHours, change: extra("  window:\n    tz: UTC\n    days: {Mon: [\"01:00\", \"02:00\"]}\n")},
		{name: "a person is in the session", want: decide.AtLimitHeld, gap: limitsGapPersonHere, after: func(t *testing.T, w *limitsTestWorld, name string) {
			r := claim.Record{Version: claim.Version, Kind: claim.KindSession, Loop: name, Scope: "session", Since: w.now.Add(-time.Hour), At: w.now.Add(-time.Hour), Until: w.now.Add(time.Hour), By: claim.By{Kind: claim.ByPerson}, Generation: 1}
			if _, err := claim.Update(claim.Dir(w.stateDir(name)), claim.KindSession, func(*claim.Record, bool) (claim.Change, error) { return claim.Change{Next: &r}, nil }); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a refusal is open", want: decide.AtLimitWaits, gap: limitsGapRefusal, change: func(w *limitsTestWorld, l *limitsTestLoop) {
			l.state.Refusals = state.RefusalGauge{Target: state.Primary, Streak: 2, StreakSince: w.now.Add(-time.Hour), LastAt: w.now.Add(-30 * time.Minute)}
		}},
		{name: "the deadline has passed", want: decide.AtLimitHolds, gap: limitsGapAllowance, change: extra("  limits:\n    deadline: 2026-12-01T00:00:00Z\n")},
		{name: "all its messages are used", want: decide.AtLimitHolds, gap: limitsGapAllowance, change: extra("  limits:\n    max_sends: 1\n"), after: func(t *testing.T, w *limitsTestWorld, name string) {
			l, err := state.LoadLedger(w.stateDir(name))
			if err != nil {
				t.Fatal(err)
			}
			one := int64(1)
			l.Used = &one
			limitsWriteJSON(t, filepath.Join(w.stateDir(name), state.SendsName), l)
		}},
		{name: "no progress for too long", want: decide.AtLimitHolds, gap: limitsGapAllowance, says: "longer than its no-progress limit", change: hour, after: quiet(5 * time.Hour)},
		{name: "a person resumed it after an unconfirmed message", want: decide.AtLimitWaits, says: "nothing moves at its next check", change: func(_ *limitsTestWorld, l *limitsTestLoop) { l.state.SkipHandoffOnce = true }},
		{name: "the limit resets soon", want: decide.AtLimitWaits, says: "this limit resets in 12 min", change: extra("  errors:\n    wait_if_reset_within: 30m\n"),
			after: func(t *testing.T, w *limitsTestWorld, name string) {
				if err := state.SaveUsageLimit(w.stateDir(name), &state.UsageLimit{Target: state.Primary, ResetsAt: w.now.Add(12 * time.Minute), ObservedAt: w.now.Add(-time.Minute)}); err != nil {
					t.Fatal(err)
				}
			}, turn: func(w *limitsTestWorld) decide.Observation {
				return decide.Observation{ResetsAt: w.now.Add(12 * time.Minute)}
			}},
		{name: "moving on is off", want: decide.AtLimitWaits, gap: limitsGapMovingOff, change: extra("  errors:\n    failover_on: []\n")},
		{name: "held", want: decide.AtLimitHeld, gap: limitsGapHeld, change: controls(func(c *control.File) { c.AwaitingUser = true })},
		{name: "paused", want: decide.AtLimitHeld, gap: limitsGapHeld, change: controls(func(c *control.File) { c.Paused = true })},
		{name: "stopped", want: decide.AtLimitStopped, gap: limitsGapHeld, change: controls(func(c *control.File) { c.Stop = true })},
	} {
		cases = append(cases, both(c)...)
	}
	return cases
}

func (c limitsCase) build(t *testing.T, w *limitsTestWorld, name string) limitsTestLoop {
	l := limitsTestLoop{name: name, agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn(), health: w.passed("claude-medium", "codex-headless")}
	if c.bb {
		l.agent, l.own, l.health = "", limitsCompareBB, w.passed("codex-new", "codex-other")
	}
	if c.alone {
		l.own = limitsTestOwn
	}
	if c.base != nil {
		c.base(w, &l)
	}
	return l
}

func TestLimitsPlanSaysWhatACheckDoes(t *testing.T) {
	for _, c := range limitsCompareCases() {
		t.Run(c.name, func(t *testing.T) {
			see := func(name string, facts bool) (limitPlanLoop, limitsChecked) {
				w := newLimitsTestWorld(t, limitsTestDefault)
				l := c.build(t, w, name)
				if facts && c.change != nil {
					c.change(w, &l)
				}
				w.add(t, l)
				if facts && c.after != nil {
					c.after(t, w, name)
				} else if l.own == limitsCompareMetered {
					limitsApprove(t, w, name)
				}
				turn := decide.Observation{}
				if facts && c.turn != nil {
					turn = c.turn(w)
				}
				plan := w.plan(t, true, name).Loops[0]
				return plan, w.check(t, name, plan, turn)
			}
			plan, check := see("example-with", true)
			if why := limitsDisagree(plan, check); why != "" {
				t.Fatalf("%s\nsummary %s\nsteps %+v", why, plan.Summary, plan.Steps)
			}
			if check.kind != c.want || check.moved != c.next {
				t.Fatalf("the check did %+v, the case expects %s %s", check, c.want, c.next)
			}
			if c.gap != "" && !slices.Contains(limitsCodes(plan), c.gap) {
				t.Errorf("gaps = %v, want %s", limitsCodes(plan), c.gap)
			}
			if !strings.Contains(plan.Summary, c.says) {
				t.Errorf("summary = %q, want %q in it", plan.Summary, c.says)
			}
			free, freeCheck := see("example-without", false)
			if why := limitsDisagree(free, freeCheck); why != "" {
				t.Fatalf("without the fact: %s\nsummary %s", why, free.Summary)
			}
			if limitsDisagree(free, check) == "" {
				t.Fatalf("a plan that leaves the fact out passes the comparison too, so this case tests nothing: %s", free.Summary)
			}
		})
	}
}

func TestLimitsPlanWithinItsNoProgressLimit(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	for _, tt := range []struct {
		name string
		p    *state.Progress
		raw  string
		want decide.AtLimitKind
	}{
		{"example-recent", &state.Progress{ChangedAt: w.now.Add(-30 * time.Minute)}, "", decide.AtLimitNext},
		{"example-renewed", &state.Progress{ChangedAt: w.now.Add(-5 * time.Hour), Held: 270 * time.Minute}, "", decide.AtLimitNext},
		{"example-first", nil, "", decide.AtLimitNext},
		{"example-broken", nil, "{", decide.AtLimitStopped},
	} {
		w.add(t, limitsTestLoop{name: tt.name, own: limitsCompareBB, control: limitsOn(), health: w.passed("codex-new", "codex-other"),
			extra: "  limits:\n    no_progress_timeout: 1h\n  progress:\n    repositories: [" + w.project + "]\n"})
		path := filepath.Join(w.stateDir(tt.name), state.ProgressName)
		if tt.p != nil {
			tt.p.Version, tt.p.Sources, tt.p.Fingerprint, tt.p.ObservedAt = 1, state.ProgressSources([]string{w.project}), "example", w.now.Add(-2*time.Minute)
			limitsWriteJSON(t, path, tt.p)
		} else if tt.raw != "" {
			if err := os.WriteFile(path, []byte(tt.raw), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		l := w.plan(t, true, tt.name).Loops[0]
		if l.Outcome != string(tt.want) {
			t.Errorf("%s: %s %q", tt.name, l.Outcome, l.Summary)
		}
		if tt.want == decide.AtLimitStopped {
			if !slices.Contains(limitsCodes(l), limitsGapAllowance) {
				t.Errorf("%s: gaps %v", tt.name, limitsCodes(l))
			}
		} else if why := limitsDisagree(l, w.check(t, tt.name, l, decide.Observation{})); why != "" {
			t.Errorf("%s: %s", tt.name, why)
		}
	}
}

func TestLimitsPlanWhenAStepFailsItsLastCheck(t *testing.T) {
	for _, tt := range []struct {
		name, agent, own, first, second string
	}{
		{"BB", "", limitsCompareBB, "codex-new", "codex-other"},
		{"headless", limitsTestClaudeHeadless, limitsTestHeadlessSteps, "claude-medium", "codex-headless"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			loop := limitsTestLoop{name: "example-fails", agent: tt.agent, own: tt.own, control: limitsOn(), health: w.passed(tt.first, tt.second)}
			w.add(t, loop)
			p := w.plan(t, true, "example-fails")
			got := w.check(t, "example-fails", p.Loops[0], decide.Observation{}, tt.first)
			if why := limitsDisagree(p.Loops[0], limitsChecked{moved: tt.first, kind: decide.AtLimitNext}); why != "" {
				t.Fatal(why)
			}
			if got.moved != tt.second {
				t.Fatalf("the check moved to %q, want %q", got.moved, tt.second)
			}
			if !strings.Contains(p.Basis, "The check at the limit decides") || !strings.Contains(p.Basis, "goes on to the next one if that fails") {
				t.Fatalf("basis = %q", p.Basis)
			}
			loop.name = "example-failed"
			loop.health = w.passed(tt.second)
			loop.health[tt.first] = w.checked(-20*time.Minute, false, "rate_limit")
			w.add(t, loop)
			if why := limitsDisagree(w.plan(t, true, "example-failed").Loops[0], got); why != "" {
				t.Fatalf("with the failure recorded: %s", why)
			}
		})
	}
}

func TestLimitsPlanWithNoResetTime(t *testing.T) {
	grok := "  adapter: cursor\n  provider: cursor\n  cursor:\n    cli: CLI\n    workdir: WORKDIR\n    model: grok-example\n    transport: acp\n"
	for _, tt := range []struct {
		name, agent string
		turn        decide.Observation
		want        decide.AtLimitKind
		says        string
	}{
		{"Grok Build over ACP", grok, decide.Observation{ResetUnknown: true}, decide.AtLimitHolds, "Grok Build does not say when a limit resets"},
		{"headless Claude Code", limitsTestClaudeHeadless, decide.Observation{}, decide.AtLimitWaits, "it waits for the reset"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			w.add(t, limitsTestLoop{name: "example-alone", agent: tt.agent, control: limitsOn()})
			l := w.plan(t, true, "").Loops[0]
			if why := limitsDisagree(l, w.check(t, "example-alone", l, tt.turn)); why != "" || l.Outcome != string(tt.want) || !strings.Contains(l.Summary, tt.says) {
				t.Fatalf("%s\n%s %q", why, l.Outcome, l.Summary)
			}
		})
	}
}

func TestLimitsPlanWithNoResetTimeAndEveryStepAtALimit(t *testing.T) {
	grok := "  adapter: cursor\n  provider: cursor\n  cursor:\n    cli: CLI\n    workdir: WORKDIR\n    model: grok-example\n    transport: acp\n"
	w := newLimitsTestWorld(t, limitsTestDefault)
	limited := map[string]*health.Entry{}
	for _, id := range []string{"claude-medium", "codex-headless"} {
		limited[id] = w.checked(-20*time.Minute, false, "rate_limit")
	}
	w.add(t, limitsTestLoop{name: "example-all-limited", agent: grok, own: limitsTestHeadlessSteps, control: limitsOn(), health: limited})
	l := w.plan(t, true, "").Loops[0]
	got := w.check(t, "example-all-limited", l, decide.Observation{ResetUnknown: true}, "claude-medium", "codex-headless")
	if why := limitsDisagree(l, got); why != "" || l.Outcome != string(decide.AtLimitWaits) {
		t.Fatalf("%s\n%s %q", why, l.Outcome, l.Summary)
	}
	if !strings.Contains(l.Summary, "tries again later and keeps checking its fallbacks") {
		t.Fatalf("%q", l.Summary)
	}
}

func TestLimitsPlanRetryLineIsWhatACheckDoes(t *testing.T) {
	for _, tt := range []struct {
		name  string
		turn  func(time.Time) decide.Observation
		moves bool
	}{
		{"reset time known", func(now time.Time) decide.Observation {
			return decide.Observation{Retrying: true, ResetsAt: now.Add(48 * time.Hour)}
		}, true},
		{"no reset time", func(time.Time) decide.Observation {
			return decide.Observation{Retrying: true, ResetUnknown: true}
		}, false},
		{"a message is queued", func(now time.Time) decide.Observation {
			return decide.Observation{Retrying: true, Queued: 1, ResetsAt: now.Add(48 * time.Hour)}
		}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			w.add(t, limitsTestLoop{name: "example-retry", own: limitsCompareBB, control: limitsOn(), health: w.passed("codex-new", "codex-other")})
			l := w.plan(t, true, "").Loops[0]
			i := slices.IndexFunc(l.Triggers.Stays, func(x limitPlanLine) bool { return x.Code == "provider_retry" })
			if i < 0 || !strings.Contains(l.Triggers.Stays[i].Text, "when no reset time is known or a message is queued") {
				t.Fatalf("stays = %+v", l.Triggers.Stays)
			}
			if got := w.check(t, "example-retry", l, tt.turn(w.now)); (got.moved != "") != tt.moves {
				t.Fatalf("the check did %+v", got)
			}
		})
	}
}

func TestLimitsPlanWhenChecksHaveStopped(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	hourly := []time.Duration{time.Hour, time.Hour, time.Hour, time.Hour, time.Hour, time.Hour}
	for i, tt := range []struct {
		ago  time.Duration
		gaps []time.Duration
		want decide.AtLimitKind
		says string
	}{
		{72 * time.Hour, nil, decide.AtLimitStopped, "its checks have stopped"},
		{2 * time.Hour, nil, "unknown", "whether it is still being checked is unknown"},
		{40 * time.Minute, hourly, decide.AtLimitNext, "takes over"},
		{9 * time.Hour, hourly, decide.AtLimitStopped, "its checks have stopped"},
	} {
		l := w.one(t, limitsTestLoop{name: fmt.Sprintf("example-silent-%d", i), own: limitsCompareBB, control: limitsOn(), health: w.passed("codex-new", "codex-other"), state: state.File{CheckedAt: w.now.Add(-tt.ago), ScheduleGaps: tt.gaps}})
		ready := slices.ContainsFunc(l.Steps, func(s limitPlanStep) bool { return s.Ready || s.Next })
		if moves := tt.want == decide.AtLimitNext; l.Outcome != string(tt.want) || !strings.Contains(l.Summary, tt.says) || ready != moves || slices.Contains(limitsCodes(l), limitsGapNotChecking) == moves {
			t.Fatalf("%s ago: %s %q gaps %v", tt.ago, l.Outcome, l.Summary, limitsCodes(l))
		}
	}
}

func TestLimitsPlanAfterAMoveToANewConversation(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	own := limitsTestOwn + `  - id: claude-first-thread
    provider: claude-code
    adapter: bb
    group: claude-sonnet
    bb: {thread: thr_example_moved, model: claude-sonnet-5-5, cli: CLI}
`
	moved := state.File{ActiveTarget: "codex-new", TargetSetBy: state.SetByHandoff, NewThreadsCreated: 1, NewThreads: map[string]state.CreatedThread{"codex-new": {Thread: "thr_example_new", From: state.Primary}}}
	l := w.one(t, limitsTestLoop{name: "example-moved", own: own, control: limitsOn(), health: w.passed("claude-first-thread"), state: moved})
	if len(l.Steps) != 1 || l.Steps[0].Kind != limitsKindOther || l.Steps[0].PermissionText == limitsUnchangedByMove || l.Steps[0].After != "provider" || l.Now.FirstRoute {
		t.Fatalf("now %+v steps %+v", l.Now, l.Steps)
	}
	before := w.one(t, limitsTestLoop{name: "example-moved-not", own: strings.Replace(own, "thr_example_moved", "thr_example_moved_not", 1), control: limitsOn(), health: w.passed("claude-first-thread")})
	if before.Steps[1].Kind != limitsKindSame || before.Steps[1].PermissionText != limitsUnchangedByMove {
		t.Fatalf("before the move = %+v", before.Steps)
	}
}

func TestLimitsPlanListsAStepLeftOutOfItsOwnFallbacks(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	l := limitsTestLoop{name: "example-left-out", agent: limitsTestClaudeHeadless, control: limitsOn()}
	limitsMeteredBase(w, &l)
	l.extra, l.own = "", l.own[:strings.Index(l.own, "  - id: codex-headless")]
	got := w.one(t, l)
	if len(got.Steps) != 0 || len(got.Skipped) != 1 || got.Skipped[0].Code != limitsGapPayPerUse || strings.Contains(got.Skipped[0].Text, "metered_") {
		t.Fatalf("steps %+v skipped %+v", got.Steps, got.Skipped)
	}
	if strings.Contains(got.Summary, "No fallbacks are set up") || !slices.Contains(limitsCodes(got), limitsGapPayPerUse) {
		t.Fatalf("%q %v", got.Summary, limitsCodes(got))
	}
}

func TestLimitsPlanChecksOnlyWhatACheckWould(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	l := limitsTestLoop{name: "example-due", own: limitsCompareBB, control: limitsOn()}
	due := w.one(t, l)
	if due.Steps[0].Check.NextAt == nil || !strings.Contains(due.Summary, "A check that is due now runs first and can change that.") {
		t.Fatalf("%q %+v", due.Summary, due.Steps[0].Check)
	}
	if err := accounts.RecordProviderRestriction(filepath.Join(w.root, "accounts"), accounts.ProviderRestriction{Provider: "codex", RecordedAt: w.now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	l.name = "example-not-due"
	if held := w.one(t, l); held.Steps[0].Check.NextAt != nil || strings.Contains(held.Summary, "due now") {
		t.Fatalf("a held step has a next check: %q %+v", held.Summary, held.Steps[0].Check)
	}
}

func TestLimitsPlanCountsFollowersAndNamesWhatItLeavesOut(t *testing.T) {
	w := limitsFixtureWorld(t)
	all, one := w.plan(t, false, ""), w.plan(t, false, "example-borealis")
	if all.Default.Followers != 2 || one.Default.Followers != 2 {
		t.Fatalf("followers = %d and, asked for one loop, %d", all.Default.Followers, one.Default.Followers)
	}
	if n := all.NotShown; n.Completed != 1 || len(n.Loops) != 1 || n.Loops[0].Name != "example-grove" || n.Loops[0].State != limitsStateDone {
		t.Fatalf("not shown = %+v", n)
	}
}

func TestLimitsPlanSaysWhenSubscriptionSwitchingComesFirst(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-switching", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn(), health: w.passed("claude-medium", "codex-headless")})
	world := newLimitsPlanWorld(limitsPlanOptions{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), now: w.now, staleAfter: defaultStaleAfter}, w.entries)
	off := world.loop(context.Background(), w.entries[0])
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	world.switching = &studioSwitching{On: true, pointed: []string{atLimitClaudeDir(w.cfgs["example-switching"].Loop.PrimaryCandidate())}}
	on := world.loop(context.Background(), w.entries[0])
	says := func(l limitPlanLoop) bool {
		return l.Switching && strings.Contains(l.Summary, "subscription switching uses another Claude subscription") &&
			slices.ContainsFunc(l.Triggers.Stays, func(x limitPlanLine) bool { return x.Code == "subscription_switching" })
	}
	if says(off) || !says(on) {
		t.Fatalf("off %q on %q", off.Summary, on.Summary)
	}
}

func TestLimitsPlanWritesNothing(t *testing.T) {
	w := limitsFixtureWorld(t)
	files := func() map[string]string {
		out := map[string]string{}
		_ = filepath.WalkDir(w.root, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				raw, _ := os.ReadFile(path)
				out[path] = string(raw)
			}
			return err
		})
		return out
	}
	before := files()
	w.plan(t, true, "")
	after := files()
	if len(before) != len(after) {
		t.Fatalf("%d files before, %d after", len(before), len(after))
	}
	for path, raw := range before {
		if after[path] != raw {
			t.Errorf("%s changed", filepath.Base(path))
		}
	}
}

func TestLimitsPlanSaysWhenAReadingIsOld(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	used, fresh, old := 40, now.Add(-5*time.Minute), now.Add(-5*time.Hour)
	if got := limitsLimitText(limitPlanLimit{Label: "Claude weekly", UsedPercent: &used, ReadAt: &fresh}, now); got != "Claude weekly: 40% used" {
		t.Errorf("fresh = %q", got)
	}
	if got := limitsLimitText(limitPlanLimit{Label: "Claude weekly", UsedPercent: &used, ReadAt: &old}, now); got != "Claude weekly: 40% used when read 5 h ago" {
		t.Errorf("old = %q", got)
	}
}
