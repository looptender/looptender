package supervise

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/state"
)

type meteredFake struct {
	*fakeAdapter
	turns int
	cost  *float64
	basis string
	blank string
	caps  []float64
	ended time.Time
}

func (m *meteredFake) LastTurn() (string, bool) {
	if m.turns == 0 {
		return "", true
	}
	return fmt.Sprintf("example-turn-%d", m.turns), true
}

func (m *meteredFake) LatestTurnSpend() (adapter.TurnSpend, bool) {
	if m.turns == 0 || m.obs.State == decide.Active {
		return adapter.TurnSpend{}, false
	}
	id, _ := m.LastTurn()
	return adapter.TurnSpend{ID: id, EndedAt: m.ended, CostUSD: m.cost, Basis: m.basis, Counted: decide.CountedVersionNotChecked, NoUsage: m.blank}, true
}

func (m *meteredFake) CapTurn(usd float64) { m.caps = append(m.caps, usd) }

func (m *meteredFake) Send(ctx context.Context, p string, mode adapter.Mode) error {
	if m.sendErr == nil {
		m.turns++
	}
	return m.fakeAdapter.Send(ctx, p, mode)
}

type meteredWorld struct {
	*world
	fakes map[string]*meteredFake
}

func dollars(v float64) *float64 { return &v }

func meteredAgent(dir string) config.Agent {
	return config.Agent{Adapter: "claude", Provider: "claude-code", Group: "example-gateway", Billing: "metered",
		Claude: &config.Claude{Workdir: "/fictional/app", Env: map[string]string{"CLAUDE_CONFIG_DIR": dir}}}
}

func approveMetered(t *testing.T, w *world, loopCeiling float64, routes map[string]float64) {
	t.Helper()
	path, _ := config.MeteredApprovalsPath()
	a := config.MeteredApproval{Loop: "example-loop", DailyCeilingUSD: loopCeiling, Routes: map[string]config.MeteredRouteApproval{}, By: "person", At: t0}
	for id, usd := range routes {
		a.Routes[id] = config.MeteredRouteApproval{DailyCeilingUSD: usd, AccountDir: "/fictional/accounts/" + id}
	}
	if err := config.ApproveMetered(path, w.dir, a, 0); err != nil {
		t.Fatal(err)
	}
}

func newMeteredFirst(t *testing.T) (*meteredWorld, *meteredFake) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Agent = meteredAgent("/fictional/accounts/primary")
	w.cfg.Loop.Metered = &config.Metered{DailyCeilingUSD: 10, Allow: []config.MeteredAllow{{Route: "primary", DailyCeilingUSD: 5}}}
	approveMetered(t, w, 10, map[string]float64{"primary": 5})
	f := &meteredFake{fakeAdapter: w.primary(decide.Observation{State: decide.Idle})}
	return &meteredWorld{world: w, fakes: map[string]*meteredFake{state.Primary: f}}, f
}

func (w *meteredWorld) check(t *testing.T, at time.Time) Result {
	t.Helper()
	o := w.opts(at)
	plain := o.NewAdapter
	o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
		if f, ok := w.fakes[target]; ok {
			return f, nil
		}
		return plain(a, dir, target)
	}
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil {
		t.Fatalf("tick at %v: %v", at, err)
	}
	return res
}

func (w *meteredWorld) resume(t *testing.T) {
	t.Helper()
	if _, err := control.Update(w.dir, func(f *control.File) { f.AwaitingUser, f.Note = false, "" }); err != nil {
		t.Fatal(err)
	}
}

func (w *meteredWorld) spend(t *testing.T) spendlog.File {
	t.Helper()
	f, err := spendlog.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAMeteredTurnIsCappedRecordedAndHeldAtTheCeiling(t *testing.T) {
	w, f := newMeteredFirst(t)
	if res := w.check(t, t0); res.Action != "wake" || len(f.caps) != 1 || f.caps[0] != 5 {
		t.Fatalf("first turn %+v caps %v", res, f.caps)
	}
	if s := w.spend(t); len(s.Turns) != 1 || !s.Turns[0].Open || s.Turns[0].Turn != "example-turn-1" {
		t.Fatalf("no record of the started turn: %+v", s)
	}
	f.cost, f.ended = dollars(3.214), t0.Add(time.Hour)
	if res := w.check(t, t0.Add(2*time.Hour)); res.Action != "wake" || len(f.caps) != 2 || f.caps[1] != 1.78 {
		t.Fatalf("second turn %+v caps %v", res, f.caps)
	}
	f.cost, f.ended = dollars(1.9), t0.Add(3*time.Hour)
	res := w.check(t, t0.Add(4*time.Hour))
	if res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendCeiling+": metered route primary") || len(f.sent) != 2 {
		t.Fatalf("at the ceiling %+v, %d sends", res, len(f.sent))
	}
	w.resume(t)
	if res := w.check(t, t0.Add(5*time.Hour)); res.Action != "await_user" || len(f.sent) != 2 {
		t.Fatalf("a resume alone lifted the ceiling: %+v", res)
	}
	w.resume(t)
	if res := w.check(t, t0.Add(13*time.Hour)); res.Action != "wake" || f.caps[2] != 5 {
		t.Fatalf("a new UTC day %+v caps %v", res, f.caps)
	}
}

func TestAMeteredTurnWithNoSpendReadingHoldsUntilThatTurnIsCleared(t *testing.T) {
	w, f := newMeteredFirst(t)
	w.check(t, t0)
	f.ended = t0.Add(time.Hour)
	res := w.check(t, t0.Add(2*time.Hour))
	if res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendUnknown+":") || len(f.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	w.resume(t)
	if res := w.check(t, t0.Add(3*time.Hour)); res.Action != "await_user" {
		t.Fatalf("a resume alone cleared unknown spend: %+v", res)
	}
	id := w.spend(t).Turns[0].ID
	if _, err := spendlog.Update(w.dir, func(s *spendlog.File) error { _, err := s.Clear(id, t0.Add(4*time.Hour)); return err }); err != nil {
		t.Fatal(err)
	}
	w.resume(t)
	if res := w.check(t, t0.Add(4*time.Hour)); res.Action != "wake" || len(f.sent) != 2 {
		t.Fatalf("after clearing %+v", res)
	}
}

func TestAGuessedPriceIsRecordedAsOneAndDoesNotHold(t *testing.T) {
	w, f := newMeteredFirst(t)
	f.cost, f.basis, f.ended = dollars(0.42), decide.PriceGuessed, t0.Add(time.Minute)
	w.check(t, t0)
	if res := w.check(t, t0.Add(2*time.Hour)); res.Action == "await_user" {
		t.Fatalf("%+v", res)
	}
	if s := w.spend(t); s.Turns[0].Basis != decide.PriceGuessed || s.Turns[0].Counted != decide.CountedVersionNotChecked || s.Turns[0].CostUSD == nil || *s.Turns[0].CostUSD != 0.42 {
		t.Fatalf("%+v", s)
	}
}

func TestATurnWithoutReportedUsageHoldsAndSaysWhy(t *testing.T) {
	w, f := newMeteredFirst(t)
	f.blank, f.ended = decide.NoUsage, t0.Add(time.Minute)
	w.check(t, t0)
	res := w.check(t, t0.Add(2*time.Hour))
	if res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendUnknown+":") || !strings.Contains(res.Reason, "(the endpoint reported no usage for this turn)") || len(f.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	s := w.spend(t)
	if s.Turns[0].NoUsage != decide.NoUsage {
		t.Fatalf("%+v", s)
	}
	if _, err := spendlog.Update(w.dir, func(s *spendlog.File) error { _, err := s.Clear(s.Turns[0].ID, t0.Add(2*time.Hour)); return err }); err != nil {
		t.Fatal(err)
	}
	w.resume(t)
	if res := w.check(t, t0.Add(3*time.Hour)); res.Action != "wake" || len(f.sent) != 2 {
		t.Fatalf("after clearing %+v", res)
	}
}

func TestARunningMeteredTurnIsNotUnknownSpend(t *testing.T) {
	w, f := newMeteredFirst(t)
	w.check(t, t0)
	f.obs.State = decide.Active
	if res := w.check(t, t0.Add(10*time.Minute)); res.Action != "none" {
		t.Fatalf("%+v", res)
	}
}

func TestALostTurnStillCountsAsUnknownWhileAnotherRuns(t *testing.T) {
	w, f := newMeteredFirst(t)
	w.check(t, t0)
	s := w.spend(t)
	running := s.Turns[0].ID
	lost, err := s.Begin(state.Primary, t0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	f.obs.State = decide.Active
	x := &tick{loop: w.cfg.Loop, metered: &meteredState{spend: s}}
	x.settleSpend(f, state.Primary, f.obs)
	if x.metered.running != running || running == lost || !decide.SumSpend(s.Records(x.metered.running), t0).Unknown[state.Primary] {
		t.Fatalf("running %q, want %q; the lost turn is %q", x.metered.running, running, lost)
	}
}

func TestAMeteredTurnLostToACrashIsUnknownSpend(t *testing.T) {
	w, f := newMeteredFirst(t)
	if _, err := spendlog.Update(w.dir, func(s *spendlog.File) error { _, err := s.Begin("primary", t0); return err }); err != nil {
		t.Fatal(err)
	}
	if res := w.check(t, t0.Add(time.Minute)); res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendUnknown+":") || len(f.sent) != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestASendThatStartedNothingLeavesNoSpendRecord(t *testing.T) {
	w, f := newMeteredFirst(t)
	f.sendErr = adapter.ErrNotStarted{Reason: "example"}
	w.check(t, t0)
	if s := w.spend(t); len(s.Turns) != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestAnUnreadableSpendRecordHolds(t *testing.T) {
	for _, body := range []string{`{`, `{"version":2,"turns":[]}`, `{"version":1,"turns":[{"id":"a","route":"primary","at":"2026-11-09T12:00:00Z"},{"id":"a","route":"primary","at":"2026-11-09T12:00:00Z"}]}`} {
		w, f := newMeteredFirst(t)
		if err := os.WriteFile(filepath.Join(w.dir, spendlog.FileName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if res := w.check(t, t0); res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendUnknown+":") || len(f.sent) != 0 {
			t.Fatalf("%s: %+v", body, res)
		}
	}
}

func TestAMeteredFirstRouteNeedsAPersonsApproval(t *testing.T) {
	path, _ := config.MeteredApprovalsPath()
	for _, tc := range []struct {
		name    string
		approve func(*testing.T, *world)
		want    string
		cap     float64
	}{
		{"none", func(t *testing.T, w *world) { config.WithdrawMetered(path, w.dir) }, "await_user", 0},
		{"another account directory", func(t *testing.T, w *world) {
			config.ApproveMetered(path, w.dir, config.MeteredApproval{DailyCeilingUSD: 10, Routes: map[string]config.MeteredRouteApproval{"primary": {DailyCeilingUSD: 5, AccountDir: "/fictional/accounts/other"}}}, 0)
		}, "await_user", 0},
		{"a route ceiling below the configured one", func(t *testing.T, w *world) { approveMetered(t, w, 10, map[string]float64{"primary": 2}) }, "wake", 2},
		{"a loop ceiling below the configured one", func(t *testing.T, w *world) { approveMetered(t, w, 1, map[string]float64{"primary": 5}) }, "wake", 1},
		{"higher ceilings than configured", func(t *testing.T, w *world) { approveMetered(t, w, 100, map[string]float64{"primary": 50}) }, "wake", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, f := newMeteredFirst(t)
			tc.approve(t, w.world)
			res := w.check(t, t0)
			if res.Action != tc.want || (tc.cap > 0 && (len(f.caps) != 1 || f.caps[0] != tc.cap)) {
				t.Fatalf("%+v caps %v", res, f.caps)
			}
			if tc.cap == 0 && (!strings.HasPrefix(res.Reason, config.MeteredNotApproved+":") || len(f.sent) != 0) {
				t.Fatalf("%+v", res)
			}
		})
	}
}

func TestAnAgentThatCannotCapATurnNeverStartsOne(t *testing.T) {
	w, _ := newMeteredFirst(t)
	w.fakes = nil
	p := w.adapters[state.Primary]
	res := w.check(t, t0)
	if len(p.sent) != 0 || !strings.Contains(res.Reason, "metered_no_cap") {
		t.Fatalf("%+v", res)
	}
}

func newMeteredFallback(t *testing.T, usd float64) (*meteredWorld, *meteredFake) {
	t.Helper()
	w := newWorld(t, true, true)
	w.cfg.FallbackSet.Redundancy = config.Redundancy{MinHealthy: 1, Span: "none"}
	w.cfg.FallbackSet.Candidates = w.cfg.FallbackSet.Candidates[1:]
	w.cfg.FallbackSet.Candidates[0].ID = "example-gateway"
	w.cfg.FallbackSet.Candidates[0].Agent = meteredAgent("/fictional/accounts/example-gateway")
	w.cfg.Loop.Metered = &config.Metered{DailyCeilingUSD: 10, Allow: []config.MeteredAllow{{Route: "example-gateway", DailyCeilingUSD: usd}}}
	approveMetered(t, w, 10, map[string]float64{"example-gateway": usd})
	w.primary(limited)
	f := &meteredFake{fakeAdapter: &fakeAdapter{obs: decide.Observation{State: decide.Idle}}}
	return &meteredWorld{world: w, fakes: map[string]*meteredFake{"example-gateway": f}}, f
}

func spent(t *testing.T, w *meteredWorld, route string, at time.Time, cost *float64) {
	t.Helper()
	if _, err := spendlog.Update(w.dir, func(s *spendlog.File) error { return s.Settle(route, spentTurn("earlier-"+route, at, cost), at) }); err != nil {
		t.Fatal(err)
	}
}

func TestAHandoffToAMeteredRouteIsCappedAndNeverProbed(t *testing.T) {
	w, f := newMeteredFallback(t, 4)
	spent(t, w, "example-gateway", t0.Add(-time.Hour), dollars(1.5))
	res := w.check(t, t0)
	if res.Action != "handoff" || res.Target != "example-gateway" || len(f.sent) != 1 || len(f.caps) != 1 || f.caps[0] != 2.5 {
		t.Fatalf("%+v caps %v", res, f.caps)
	}
	for _, p := range w.probes {
		if strings.HasPrefix(p, "example-gateway:") {
			t.Fatalf("a metered route was probed: %v", w.probes)
		}
	}
}

func TestNoHandoffToAMeteredRouteThatIsHeld(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cost   *float64
		reason string
	}{
		{"at its ceiling", dollars(4), decide.SpendCeiling},
		{"with unknown spend", nil, decide.SpendUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, f := newMeteredFallback(t, 4)
			spent(t, w, "example-gateway", t0.Add(-time.Hour), tc.cost)
			res := w.check(t, t0)
			if res.Action != "await_user" || !strings.HasPrefix(res.Reason, tc.reason+":") || !strings.HasSuffix(res.Reason, decide.MoveHeldSuffix) || len(f.sent) != 0 {
				t.Fatalf("%+v", res)
			}
		})
		t.Run(tc.name+" passes to the next route", func(t *testing.T) {
			w, f := newMeteredFallback(t, 4)
			w.probeOK["codex-main"] = true
			spent(t, w, "example-gateway", t0.Add(-time.Hour), tc.cost)
			if res := w.check(t, t0); res.Action != "handoff" || res.Target != "codex-main" || len(f.sent) != 0 {
				t.Fatalf("%+v", res)
			}
		})
	}
}

func TestAnUnapprovedMeteredFallbackIsLeftOut(t *testing.T) {
	w, f := newMeteredFallback(t, 4)
	path, _ := config.MeteredApprovalsPath()
	if err := config.WithdrawMetered(path, w.dir); err != nil {
		t.Fatal(err)
	}
	res := w.check(t, t0)
	if res.Action == "handoff" || len(f.sent) != 0 || !strings.Contains(strings.Join(res.Warnings, "\n"), config.MeteredNotApproved) {
		t.Fatalf("%+v", res)
	}
}

func TestAFailedMeteredRouteIsNotTakenAgainAtOnce(t *testing.T) {
	w, f := newMeteredFallback(t, 4)
	w.probeOK["codex-main"] = true
	if res := w.check(t, t0); res.Target != "example-gateway" {
		t.Fatalf("%+v", res)
	}
	f.cost, f.ended, f.obs = dollars(0), t0.Add(time.Minute), limited
	if res := w.check(t, t0.Add(2*time.Minute)); res.Action != "handoff" || res.Target != "codex-main" {
		t.Fatalf("%+v", res)
	}
	w.adapters["codex-main"].obs = limited
	if res := w.check(t, t0.Add(4*time.Minute)); res.Target == "example-gateway" || len(f.sent) != 1 {
		t.Fatalf("moved back onto the route that just failed: %+v", res)
	}
}

func TestOutOfMoneyHoldsAndAResumeTriesOnce(t *testing.T) {
	w, f := newMeteredFirst(t)
	w.check(t, t0)
	f.cost, f.ended = dollars(0), t0.Add(time.Minute)
	f.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Evidence: evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(402)}}
	res := w.check(t, t0.Add(2*time.Minute))
	if res.Action != "await_user" || res.Reason != decide.SpendClassReason || res.ErrorClass != "spend" {
		t.Fatalf("%+v", res)
	}
	w.resume(t)
	if res := w.check(t, t0.Add(3*time.Minute)); res.Action != "reprompt" || res.Reason != decide.SpendAcknowledgedReason || len(f.sent) != 2 {
		t.Fatalf("after a resume %+v", res)
	}
	f.ended = t0.Add(4 * time.Minute)
	if res := w.check(t, t0.Add(5*time.Minute)); res.Action != "await_user" || len(f.sent) != 2 {
		t.Fatalf("still out of money %+v", res)
	}
}

func TestABadRequestOnAMeteredRouteHoldsAndNeverMoves(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.Agent = meteredAgent("/fictional/accounts/primary")
	w.cfg.Loop.Metered = &config.Metered{DailyCeilingUSD: 10, Allow: []config.MeteredAllow{{Route: "primary", DailyCeilingUSD: 5}}}
	approveMetered(t, w, 10, map[string]float64{"primary": 5})
	for id := range w.adapters {
		w.probeOK[id] = true
	}
	f := &meteredFake{fakeAdapter: w.primary(decide.Observation{State: decide.Idle})}
	m := &meteredWorld{world: w, fakes: map[string]*meteredFake{state.Primary: f}}
	m.check(t, t0)
	f.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Evidence: evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(400)}}
	at, reprompts := t0, 0
	for range 10 {
		f.cost, f.ended = dollars(0), at.Add(time.Minute)
		at = at.Add(time.Hour)
		res := m.check(t, at)
		if res.Action == "handoff" || res.Target != state.Primary {
			t.Fatalf("a bad request moved the loop: %+v", res)
		}
		if res.Action == "await_user" {
			if reprompts != w.cfg.Loop.Errors.MaxReprompts || res.ErrorClass != "unknown" {
				t.Fatalf("after %d re-prompts: %+v", reprompts, res)
			}
			return
		}
		if res.Action == "reprompt" {
			reprompts++
		}
	}
	t.Fatal("the loop never held")
}

func TestASubscriptionLoopWritesNoSpendRecord(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Idle})
	runTick(t, w, t0)
	if _, err := os.Stat(filepath.Join(w.dir, spendlog.FileName)); !os.IsNotExist(err) {
		t.Fatalf("err %v", err)
	}
}

func TestADryRunNeverWritesTheSpendRecord(t *testing.T) {
	w, f := newMeteredFirst(t)
	f.turns, f.cost, f.ended = 1, dollars(1), t0.Add(-time.Hour)
	o := w.opts(t0)
	o.DryRun = true
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, spendlog.FileName)); !os.IsNotExist(err) {
		t.Fatalf("err %v", err)
	}
}

func TestSwitchBackPassesOverAMeteredFirstRoute(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.Billing = "metered"
	tk := &tick{loop: w.cfg.Loop, fb: w.cfg.FallbackSet, res: &Result{}, now: t0}
	routes := tk.routesAbove("codex-main")
	if routes[0].Skip != MeteredNoProbe || routes[1].Skip != "" {
		t.Fatalf("%+v", routes)
	}
}

func TestTheSavedCurrentRouteKeepsAMeteredBasis(t *testing.T) {
	dir := t.TempDir()
	rt := config.Route{ID: "example-gateway", Provider: "claude-code", Model: "example-model", Group: "example-gateway", Enter: config.EnterHeadless, Billing: "metered", AccountDir: t.TempDir()}
	if err := saveCurrentRoute(dir, rt); err != nil {
		t.Fatal(err)
	}
	if got, ok := LoadCurrentRoute(dir); !ok || got.Billing != "metered" {
		t.Fatalf("%+v %v", got, ok)
	}
}

func TestUnknownSpendHoldsAcrossMidnightUntilCleared(t *testing.T) {
	late := time.Date(2026, 11, 9, 23, 58, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		record func(*spendlog.File) error
	}{
		{"a lost turn", func(s *spendlog.File) error { _, err := s.Begin("primary", late); return err }},
		{"a turn with no cost", func(s *spendlog.File) error { return s.Settle("primary", spentTurn("earlier", late, nil), late) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, f := newMeteredFirst(t)
			if _, err := spendlog.Update(w.dir, tc.record); err != nil {
				t.Fatal(err)
			}
			for _, after := range []time.Duration{4 * time.Minute, time.Hour, 40 * 24 * time.Hour} {
				if res := w.check(t, late.Add(after)); res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendUnknown+":") || len(f.sent) != 0 {
					t.Fatalf("after %v: %+v", after, res)
				}
				w.resume(t)
			}
			s := w.spend(t)
			if _, err := spendlog.Update(w.dir, func(u *spendlog.File) error {
				_, err := u.Clear(s.Turns[0].ID, late.Add(41*24*time.Hour))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if res := w.check(t, late.Add(41*24*time.Hour)); res.Action != "wake" {
				t.Fatalf("after clearing %+v", res)
			}
		})
	}
}

func TestAMoveBetweenMeteredRoutesWaitsForTheFirstRoutesUnknownTurn(t *testing.T) {
	w, f := newMeteredFallback(t, 4)
	w.cfg.Loop.Agent = meteredAgent("/fictional/accounts/primary")
	w.cfg.Loop.Group = "example-anthropic-key"
	w.cfg.Loop.Metered = &config.Metered{DailyCeilingUSD: 4, Allow: []config.MeteredAllow{{Route: "primary", DailyCeilingUSD: 4}, {Route: "example-gateway", DailyCeilingUSD: 4}}}
	approveMetered(t, w.world, 4, map[string]float64{"primary": 4, "example-gateway": 4})
	w.fakes[state.Primary] = &meteredFake{fakeAdapter: w.adapters[state.Primary]}
	spent(t, w, "primary", t0.Add(-time.Hour), nil)
	res := w.check(t, t0)
	if res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendUnknown+": a turn on metered route primary") || !strings.HasSuffix(res.Reason, decide.MoveHeldSuffix) || len(f.sent) != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestATurnDatedAheadHoldsUntilAnsweredAndKeepsTodaysSpend(t *testing.T) {
	w, f := newMeteredFirst(t)
	spent(t, w, "primary", t0, dollars(4.9))
	ahead := t0.AddDate(0, 0, 400)
	if _, err := spendlog.Update(w.dir, func(s *spendlog.File) error {
		return s.Settle("primary", spentTurn("ahead", ahead, dollars(0.05)), ahead)
	}); err != nil {
		t.Fatal(err)
	}
	if res := w.check(t, t0.Add(time.Minute)); res.Action != "await_user" || !strings.HasPrefix(res.Reason, decide.SpendClockBehind+":") {
		t.Fatalf("%+v", res)
	}
	if _, err := spendlog.Update(w.dir, func(s *spendlog.File) error {
		_, err := s.Clear(s.Unanswered(t0.Add(time.Minute))[0].ID, t0.Add(time.Minute))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.resume(t)
	if res := w.check(t, t0.Add(2*time.Minute)); res.Action != "wake" || len(f.caps) != 1 || f.caps[0] != 0.05 {
		t.Fatalf("%+v caps %v", res, f.caps)
	}
}

func TestATurnOnARouteTheLoopHasLeftIsStillSettled(t *testing.T) {
	w, f := newMeteredFallback(t, 4)
	w.primary(decide.Observation{State: decide.Idle})
	f.turns, f.cost, f.ended = 1, dollars(1.5), t0.Add(-time.Minute)
	if _, err := spendlog.Update(w.dir, func(s *spendlog.File) error {
		id, err := s.Begin("example-gateway", t0.Add(-time.Hour))
		s.Tag(id, "example-turn-1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.check(t, t0)
	if s := w.spend(t); len(s.Turns) != 1 || s.Turns[0].Open || s.Turns[0].CostUSD == nil || *s.Turns[0].CostUSD != 1.5 {
		t.Fatalf("%+v", s)
	}
}

func TestAnUnapprovedCurrentRouteHoldsAndIsNotLeftOut(t *testing.T) {
	w, f := newMeteredFallback(t, 4)
	if res := w.check(t, t0); res.Target != "example-gateway" {
		t.Fatalf("%+v", res)
	}
	f.cost, f.ended = dollars(0.1), t0.Add(time.Minute)
	path, _ := config.MeteredApprovalsPath()
	if err := config.WithdrawMetered(path, w.dir); err != nil {
		t.Fatal(err)
	}
	res := w.check(t, t0.Add(3*time.Hour))
	if res.Action != "await_user" || res.Target != "example-gateway" || !strings.HasPrefix(res.Reason, config.MeteredNotApproved+":") || len(f.sent) != 1 {
		t.Fatalf("%+v", res)
	}
}

func TestBeginSpendRefusesAHeldRouteByItself(t *testing.T) {
	w, f := newMeteredFirst(t)
	spent(t, w, "primary", t0, dollars(5))
	s := w.spend(t)
	tk := &tick{loop: w.cfg.Loop, res: &Result{}, now: t0, metered: &meteredState{policy: w.cfg.Loop.MeteredPolicy(), spend: s}}
	if _, err := tk.beginSpend(f, state.Primary); !errors.As(err, &adapter.ErrNotStarted{}) || !strings.Contains(err.Error(), decide.SpendCeiling) || len(f.caps) != 0 || len(w.spend(t).Turns) != 1 {
		t.Fatalf("err %v caps %v", err, f.caps)
	}
}

func TestAPlainSendErrorThatStartedNoTurnLeavesNoRecord(t *testing.T) {
	w, f := newMeteredFirst(t)
	f.sendErr = errors.New("example failure")
	o := w.opts(t0)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	Tick(context.Background(), w.cfg, o)
	if s := w.spend(t); len(f.caps) != 1 || len(s.Turns) != 0 {
		t.Fatalf("caps %v %+v", f.caps, s)
	}
}

func TestEverySpendHoldSaysSoInItsReport(t *testing.T) {
	last := func(t *testing.T, w *meteredWorld, res Result) {
		t.Helper()
		if len(w.reports) == 0 {
			t.Fatal("nothing was reported")
		}
		if e := w.reports[len(w.reports)-1]; res.Action != "await_user" || e.Type != "await_user" || e.Data["hold"] != "spend" {
			t.Fatalf("%+v reported %+v", res, e)
		}
	}
	t.Run("the provider says the route is out of money", func(t *testing.T) {
		w, f := newMeteredFirst(t)
		w.check(t, t0)
		f.cost, f.ended = dollars(0), t0.Add(time.Minute)
		f.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Evidence: evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(402)}}
		last(t, w, w.check(t, t0.Add(2*time.Minute)))
	})
	t.Run("the current route is at its ceiling", func(t *testing.T) {
		w, _ := newMeteredFirst(t)
		spent(t, w, "primary", t0.Add(-time.Hour), dollars(5))
		last(t, w, w.check(t, t0))
	})
	t.Run("the current route's spend is unknown", func(t *testing.T) {
		w, _ := newMeteredFirst(t)
		spent(t, w, "primary", t0.Add(-time.Hour), nil)
		last(t, w, w.check(t, t0))
	})
	for code, why := range map[string]string{
		decide.NoUsage:           "(the endpoint reported no usage for this turn)",
		decide.NoUsageAfterError: "(the turn ended in an error after doing work, and the endpoint reported no usage for it)",
	} {
		t.Run("the endpoint reported no usage: "+code, func(t *testing.T) {
			w, f := newMeteredFirst(t)
			w.check(t, t0)
			f.blank, f.ended = code, t0.Add(time.Minute)
			at := t0.Add(2 * time.Hour)
			if code == decide.NoUsageAfterError {
				f.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, Evidence: evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(429)}}
				at = t0.Add(2 * time.Minute)
			}
			res := w.check(t, at)
			last(t, w, res)
			if !strings.Contains(res.Reason, why) || len(f.sent) != 1 {
				t.Fatalf("%+v", res)
			}
		})
	}
	t.Run("a move onto a metered route is held", func(t *testing.T) {
		w, _ := newMeteredFallback(t, 4)
		spent(t, w, "example-gateway", t0.Add(-time.Hour), dollars(4))
		last(t, w, w.check(t, t0))
	})
	t.Run("another hold does not", func(t *testing.T) {
		w, p := declinedWorld(t, decide.ErrRestricted)
		runTick(t, w, t0)
		if e := w.reports[len(w.reports)-1]; e.Data["hold"] != "restricted" || len(p.sent) != 0 {
			t.Fatalf("%+v", e)
		}
	})
}

func spentTurn(id string, ended time.Time, cost *float64) adapter.TurnSpend {
	return adapter.TurnSpend{ID: id, EndedAt: ended, CostUSD: cost, Basis: decide.PriceListed, Counted: decide.CountedFirstTurn}
}

func TestDamagedMeteredApprovalsStartNoMeteredTurn(t *testing.T) {
	for _, damaged := range []string{"", `{"version":1,"loops":{"`, "not a record", "{}"} {
		t.Run(damaged, func(t *testing.T) {
			first, f := newMeteredFirst(t)
			path, _ := config.MeteredApprovalsPath()
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			res := first.check(t, t0)
			if res.Action != "await_user" || !strings.HasPrefix(res.Reason, config.MeteredNotApproved+": "+config.MeteredApprovalsFileName) || len(f.sent) != 0 {
				t.Fatalf("first route: %+v", res)
			}
			if err := config.WithdrawMetered(path, first.dir); !errors.Is(err, config.ErrMeteredApprovalsUnreadable) {
				t.Fatalf("withdraw = %v", err)
			}
			if err := config.ApproveMetered(path, first.dir, config.MeteredApproval{DailyCeilingUSD: 10}, 0); !errors.Is(err, config.ErrMeteredApprovalsUnreadable) {
				t.Fatalf("approve = %v", err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != damaged {
				t.Fatalf("the damaged approvals changed: %q %v", b, err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			fallback, g := newMeteredFallback(t, 4)
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			res = fallback.check(t, t0)
			if res.Action == "handoff" || len(g.sent) != 0 || !strings.Contains(strings.Join(res.Warnings, "\n"), config.MeteredApprovalsFileName) {
				t.Fatalf("fallback: %+v", res)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		})
	}
}
