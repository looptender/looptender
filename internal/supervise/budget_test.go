package supervise

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

type outage struct {
	*world
	clock           time.Time
	probeUp         map[string]bool
	probeFast       map[string]bool
	probeCalls      []string
	observeTime     time.Duration
	fingerprintTime time.Duration
	sendTime        time.Duration
	activateTime    time.Duration
	yieldTime       time.Duration
	checkNetwork    bool
	offline         bool
	onlineTime      time.Duration
	threads         ThreadCreator
	observeLimit    time.Duration
}

const reportTime = 40 * time.Second

func newOutage(t *testing.T, candidates int) *outage {
	o := &outage{world: newWorld(t, true, true), clock: t0, probeUp: map[string]bool{}, probeFast: map[string]bool{}, observeTime: time.Second}
	o.cfg.Loop.Report = &config.Report{}
	o.cfg.FallbackSet.Candidates = nil
	for i := 0; i < candidates; i++ {
		id := fmt.Sprintf("fallback-%d", i+1)
		c := config.Candidate{ID: id, Probe: config.Probe{Kind: "command", Command: []string{"x"}}}
		c.Agent = config.Agent{Adapter: "bb", Provider: fmt.Sprintf("provider-%d", i+1), Group: fmt.Sprintf("account-%d", i+1), BB: &config.BB{Thread: "thr_" + id}}
		o.cfg.FallbackSet.Candidates = append(o.cfg.FallbackSet.Candidates, c)
	}
	o.cfg.FallbackSet.Probe.Timeout = config.Duration{Duration: 90 * time.Second}
	return o
}

func (o *outage) Report(ctx context.Context, e report.Event) error {
	limit := reportTime
	if d, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(d).Round(time.Second))
	}
	o.clock = o.clock.Add(limit)
	o.reports = append(o.reports, e)
	return fmt.Errorf("fictional network unreachable")
}

type slowAdapter struct {
	adapter.Adapter
	o *outage
}

func (s slowAdapter) Observe(ctx context.Context) (decide.Observation, error) {
	if d, ok := ctx.Deadline(); ok {
		s.o.observeLimit = time.Until(d).Round(time.Second)
	}
	s.o.clock = s.o.clock.Add(s.o.observeTime)
	return s.Adapter.Observe(ctx)
}

func (s slowAdapter) Activate(ctx context.Context) error {
	s.o.clock = s.o.clock.Add(s.o.activateTime)
	if act, ok := s.Adapter.(adapter.Activator); ok {
		return act.Activate(ctx)
	}
	return nil
}

func (s slowAdapter) Send(ctx context.Context, prompt string, mode adapter.Mode) error {
	s.o.clock = s.o.clock.Add(s.o.sendTime)
	return s.Adapter.Send(ctx, prompt, mode)
}

func (o *outage) tick(t *testing.T, at time.Time) (Result, time.Duration, error) {
	t.Helper()
	opts := o.world.opts(at)
	inner := opts.NewAdapter
	opts.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
		ad, err := inner(a, dir, target)
		return slowAdapter{ad, o}, err
	}
	opts.Reporter = o
	if o.threads != nil {
		opts.Threads = func(string) ThreadCreator { return o.threads }
	}
	opts.Clock = func() time.Time { return o.clock }
	if o.checkNetwork {
		opts.Online = func(context.Context) bool {
			if o.offline {
				o.clock = o.clock.Add(config.DefaultNetworkTimeout)
				return false
			}
			o.clock = o.clock.Add(max(time.Second, o.onlineTime))
			return true
		}
	}
	opts.Busy = func(context.Context, config.Yield) (bool, error) {
		o.clock = o.clock.Add(o.yieldTime)
		return false, nil
	}
	opts.Fingerprint = func([]string) (string, error) {
		o.clock = o.clock.Add(o.fingerprintTime)
		return "same", nil
	}
	opts.Probe = func(_ context.Context, c config.Candidate, tier probe.Tier, timeout time.Duration) probe.Result {
		o.probeCalls = append(o.probeCalls, fmt.Sprintf("%s:%s:%s", c.ID, tier, timeout))
		if o.probeUp[c.ID] {
			o.clock = o.clock.Add(2 * time.Second)
			return probe.Result{OK: true}
		}
		if o.probeFast[c.ID] {
			o.clock = o.clock.Add(2 * time.Second)
			return probe.Result{ErrorClass: string(decide.ErrAuth)}
		}
		o.clock = o.clock.Add(timeout)
		return probe.Result{ErrorClass: string(decide.ErrUnknown), Detail: "timeout", TimedOut: true}
	}
	start := o.clock
	r, err := Tick(context.Background(), o.cfg, opts)
	return r, o.clock.Sub(start), err
}

func skipped(r Result) (notRun, cut, ran int) {
	for _, p := range r.Probes {
		switch p.Skipped {
		case "tick_timeout":
			notRun++
		case "cut_short":
			cut++
		default:
			ran++
		}
	}
	return
}

func (o *outage) next(t *testing.T, i int) (Result, time.Duration) {
	t.Helper()
	at := t0.Add(time.Duration(i) * 10 * time.Minute)
	if o.clock.Before(at) {
		o.clock = at
	}
	r, took, err := o.tick(t, at)
	if err != nil || !r.Recorded {
		t.Fatalf("check %d: %+v %v", i, r, err)
	}
	return r, took
}

func TestTickBudgetBoundsProbesDuringAnOutage(t *testing.T) {
	o := newOutage(t, 4)
	p := o.primary(decide.Observation{State: decide.Idle})
	for i := 0; i < 4; i++ {
		o.probeCalls = nil
		r, took := o.next(t, i)
		if took > 3*time.Minute {
			t.Fatalf("check %d took %s, over the default budget", i, took)
		}
		want := fmt.Sprintf("fallback-%d:scheduled:1m30s", i+1)
		if notRun, cut, ran := skipped(r); ran != 1 || cut != 0 || notRun != 3-i || len(o.probeCalls) != 1 || o.probeCalls[0] != want {
			t.Fatalf("check %d: ran=%d notRun=%d cut=%d calls=%v", i, ran, notRun, cut, o.probeCalls)
		}
		if r.Action != "wake" || len(p.sent) != i+1 || r.Outcome != "succeeded" {
			t.Fatalf("check %d: the idle session was not woken: %+v", i, r)
		}
		if i < 3 && !strings.Contains(strings.Join(r.Warnings, "\n"), "loop.tick_timeout") {
			t.Fatalf("warnings: %v", r.Warnings)
		}
	}
	reg, _ := health.Load(o.dir)
	if got := reg.IDs(); len(got) != 4 {
		t.Fatalf("recorded probes: %v", got)
	}
	st, _ := state.Load(o.dir)
	if st.LastCheck == nil || st.LastCheck.Action != "wake" {
		t.Fatalf("check not recorded: %+v", st.LastCheck)
	}
}

func TestHungFallbackDoesNotStarveScheduledProbes(t *testing.T) {
	o := newOutage(t, 4)
	for _, id := range []string{"fallback-2", "fallback-3", "fallback-4"} {
		o.probeUp[id] = true
	}
	o.primary(decide.Observation{State: decide.Active})
	var met int
	for i := 0; i < 6; i++ {
		r, took := o.next(t, i)
		if took > 3*time.Minute {
			t.Fatalf("check %d took %s", i, took)
		}
		if r.Redundancy != nil && r.Redundancy.Meets && met == 0 {
			met = i + 1
		}
	}
	if met != 2 {
		t.Fatalf("redundancy first met at check %d, want 2", met)
	}
	calls := strings.Join(o.probeCalls, " ")
	for i := 1; i <= 4; i++ {
		if n := strings.Count(calls, fmt.Sprintf("fallback-%d:scheduled:1m30s", i)); n != 1 {
			t.Fatalf("fallback-%d probed %d times: %s", i, n, calls)
		}
	}
	if strings.Contains(calls, "scheduled:") && strings.Count(calls, ":1m30s") != len(o.probeCalls) {
		t.Fatalf("a scheduled probe was shortened: %s", calls)
	}
	reg, _ := health.Load(o.dir)
	if e := reg.Candidates["fallback-1"]; e == nil || e.Last == nil || e.Last.OK || !e.Last.TimedOut || e.ProbesToday != 1 {
		t.Fatalf("the hung probe was not recorded and counted: %+v", e)
	}
}

func healthyThenHung(t *testing.T, o *outage, hung ...string) int {
	t.Helper()
	for _, c := range o.cfg.FallbackSet.Candidates {
		o.probeUp[c.ID] = true
	}
	if r, _ := o.next(t, 0); r.Redundancy == nil || !r.Redundancy.Meets {
		t.Fatalf("fallbacks not confirmed healthy: %+v", r)
	}
	for _, id := range hung {
		o.probeUp[id] = false
	}
	o.probeCalls = nil
	return 5 * 6
}

func TestHandoffReachesAWorkingFallbackPastHangingOnes(t *testing.T) {
	o := newOutage(t, 3)
	o.cfg.FallbackSet.Redundancy.MinHealthy = 1
	p := o.primary(decide.Observation{State: decide.Idle})
	first := healthyThenHung(t, o, "fallback-1", "fallback-2")
	sends := len(p.sent)
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}

	r, took := o.next(t, first)
	st, _ := state.Load(o.dir)
	if r.Action != "none" || !strings.HasPrefix(r.Reason, decide.HandoffDeferredReason) || took > 3*time.Minute || len(p.sent) != sends || st.Reprompts != 0 || st.HandoffDeferrals != 1 || st.ExactCut["fallback-2"] != 1 {
		t.Fatalf("%+v took=%s state=%+v", r, took, st)
	}
	if notRun, cut, ran := skipped(r); cut != 1 || notRun < 1 || ran != 1 {
		t.Fatalf("%+v", r.Probes)
	}
	j, _ := incident.Load(o.dir)
	last := j.Records[len(j.Records)-1]
	if n := len(last.Decisions.Evaluations); n != 2 || last.Decisions.Evaluations[n-1].Stage != "handoff_deferred" || last.Cause != "handoff_deferred" {
		t.Fatalf("deferral not in incident history: %+v cause=%s", last.Decisions.Evaluations, last.Cause)
	}

	r, took = o.next(t, first+1)
	if r.Action != "handoff" || r.Target != "fallback-3" || took > 3*time.Minute {
		t.Fatalf("the working fallback was not reached: %+v took=%s", r, took)
	}
	if st, _ := state.Load(o.dir); st.HandoffDeferrals != 0 || len(st.ExactCut) != 0 {
		t.Fatalf("deferral state kept after the handoff: %+v", st)
	}
}

func TestHandoffDeferralIsBounded(t *testing.T) {
	o := newOutage(t, 2)
	p := o.primary(decide.Observation{State: decide.Idle})
	first := healthyThenHung(t, o, "fallback-1", "fallback-2")
	sends := len(p.sent)
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	var actions []string
	for i := 0; i < 8; i++ {
		r, took := o.next(t, first+i)
		if took > 3*time.Minute {
			t.Fatalf("check %d took %s", i, took)
		}
		actions = append(actions, r.Action)
		if r.Action == "await_user" {
			break
		}
	}
	got := strings.Join(actions, ",")
	if !strings.HasSuffix(got, "await_user") || strings.Count(got, "none") > 4 || len(p.sent) == sends {
		t.Fatalf("deferral was not bounded: %s (sends %d)", got, len(p.sent)-sends)
	}
	reg, _ := health.Load(o.dir)
	for _, id := range []string{"fallback-1", "fallback-2"} {
		if e := reg.Candidates[id]; e == nil || e.Last == nil || e.Last.OK {
			t.Fatalf("%s still listed healthy: %+v", id, e)
		}
	}
	if ctl, _ := control.Load(o.dir); !ctl.AwaitingUser {
		t.Fatal("hold not persisted")
	}
}

func TestHandoffWaitsForTheNextCheckWhenTheBudgetIsSpent(t *testing.T) {
	o := newOutage(t, 2)
	p := o.primary(decide.Observation{State: decide.Idle})
	healthyThenHung(t, o)
	sends := len(p.sent)
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	o.observeTime = 175 * time.Second
	r, _ := o.next(t, 1)
	st, _ := state.Load(o.dir)
	ctl, _ := control.Load(o.dir)
	if r.Action != "none" || !strings.HasPrefix(r.Reason, decide.HandoffDeferredReason) || len(p.sent) != sends || st.Reprompts != 0 || st.Target() != state.Primary || ctl.AwaitingUser {
		t.Fatalf("%+v reprompts=%d", r, st.Reprompts)
	}
	if notRun, _, _ := skipped(r); notRun != 1 || len(o.probeCalls) != 0 {
		t.Fatalf("%+v %v", r.Probes, o.probeCalls)
	}
	o.observeTime = time.Second
	if r, _ := o.next(t, 2); r.Action != "handoff" || r.Target != "fallback-1" {
		t.Fatalf("next check did not hand off: %+v", r)
	}
}

func TestStopAndPauseAreHonoredWithNoBudgetLeft(t *testing.T) {
	for _, kind := range []string{"stop", "pause"} {
		t.Run(kind, func(t *testing.T) {
			o := newOutage(t, 4)
			p := o.primary(decide.Observation{State: decide.Active})
			if _, err := control.Update(o.dir, func(f *control.File) { f.Stop, f.Paused = kind == "stop", kind == "pause" }); err != nil {
				t.Fatal(err)
			}
			o.observeTime = time.Hour
			r, _, err := o.tick(t, t0)
			if err != nil || !r.Recorded || len(o.probeCalls) != 0 || len(p.sent) != 0 {
				t.Fatalf("%+v %v", r, err)
			}
			if kind == "stop" && (r.Action != "stop" || p.stopped != 1) {
				t.Fatalf("stop not delivered: %+v", r)
			}
			if kind == "pause" && r.Reason != "paused" {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestReportAfterTheBudgetIsBrief(t *testing.T) {
	o := newOutage(t, 0)
	o.cfg.FallbackSet = nil
	o.cfg.Loop.Errors.MaxReprompts = 1
	o.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth})
	o.observeTime = time.Hour
	r, took, err := o.tick(t, t0)
	if err != nil || r.Action != "await_user" || o.reportTypes() != "await_user" || took != time.Hour+10*time.Second {
		t.Fatalf("%+v took=%s reports=%s %v", r, took, o.reportTypes(), err)
	}
}

func TestCheckEndsWithinItsHardLimitInEveryCombination(t *testing.T) {
	for _, tc := range []struct {
		name         string
		probeTimeout time.Duration
		budget       time.Duration
	}{
		{"defaults", 90 * time.Second, 3 * time.Minute},
		{"probe timeout 2m, budget grown to 3m30s", 2 * time.Minute, 3*time.Minute + 30*time.Second},
	} {
		for _, net := range []struct {
			name        string
			offline     bool
			onlineTime  time.Duration
			verifyDue   bool
			earlier     int
			probe       bool
			wakeUngated bool
			wants       string
		}{
			{name: "up", wants: "wake"},
			{name: "up at the check's limit", onlineTime: config.DefaultNetworkTimeout, wants: "wake"},
			{name: "down", offline: true, wants: "none"},
			{name: "down past verify_after, probe", offline: true, verifyDue: true, probe: true, wants: "none"},
			{name: "down at the second look, probe", offline: true, verifyDue: true, earlier: 1, probe: true, wants: "wake"},
			{name: "down past verify_after, no probe", offline: true, verifyDue: true, wants: "wake"},
			{name: "down, check set aside for wakes", offline: true, wakeUngated: true, wants: "wake"},
		} {
			t.Run(tc.name+"/"+net.name, func(t *testing.T) {
				t.Parallel()
				idleActions := map[string]bool{}
				limit := tc.budget + config.TickTail
				var worst time.Duration
				var where string
				runs := 0
				for mask := 0; mask < 32; mask++ {
					slow := func(bit int, d time.Duration) time.Duration {
						if mask&(1<<bit) != 0 {
							return d
						}
						return 0
					}
					for _, obs := range []decide.Observation{
						{State: decide.Idle},
						{State: decide.Active},
						{State: decide.Error, ErrorClass: decide.ErrRateLimit},
						{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: t0.Add(72 * time.Hour)},
						{State: decide.Error, ErrorClass: decide.ErrUnknown},
						{State: decide.Error, ErrorClass: decide.ErrAuth},
						{State: decide.Idle, ErroredChildren: []string{"thr_child_a", "thr_child_b"}},
					} {
						if net.name != "up" && obs.State != decide.Idle && !slices.Contains([]int{0, 4, 6, 31}, mask) {
							continue
						}
						for _, healthyFirst := range []bool{false, true} {
							o := newOutage(t, 4)
							o.cfg.Loop.TickTimeout = config.Duration{Duration: tc.budget}
							o.cfg.FallbackSet.Probe.Timeout = config.Duration{Duration: tc.probeTimeout}
							o.cfg.Loop.Progress.Repositories = []string{"/example/project"}
							o.cfg.Loop.Errors.ReportWaitAfter = config.Duration{Duration: time.Hour}
							o.cfg.Loop.Yield = &config.Yield{BusyCommand: []string{"x"}}
							for i := range o.cfg.FallbackSet.Candidates {
								o.cfg.FallbackSet.Candidates[i].BB.Model = "example-model"
							}
							p := o.primary(decide.Observation{State: decide.Idle})
							first := 0
							if healthyFirst {
								first = healthyThenHung(t, o, "fallback-1", "fallback-2", "fallback-3", "fallback-4")
							}
							o.checkNetwork, o.offline, o.onlineTime = true, net.offline, net.onlineTime
							if net.probe {
								o.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
							}
							if net.wakeUngated {
								if err := state.SetNetworkCheckAsideForWakes(o.dir, t0); err != nil {
									t.Fatal(err)
								}
							}
							if net.verifyDue {
								st, err := state.Load(o.dir)
								if err != nil {
									t.Fatal(err)
								}
								st.NetworkDownSince = t0.Add(-24 * time.Hour)
								if st.NetworkVerifications = net.earlier; net.earlier > 0 {
									st.NetworkVerifiedAt = t0.Add(-23 * time.Hour)
								}
								if err := state.Save(o.dir, st); err != nil {
									t.Fatal(err)
								}
							}
							o.yieldTime = slow(0, 10*time.Second)
							o.observeTime = time.Second + slow(1, observeTimeout-time.Second)
							o.fingerprintTime = slow(2, state.FingerprintTimeout)
							o.sendTime = slow(3, 30*time.Second)
							o.activateTime = slow(4, 30*time.Second)
							p.obs = obs
							for i := 1; i <= 3; i++ {
								r, took := o.next(t, first+i)
								runs++
								if obs.State == decide.Idle {
									idleActions[r.Action] = true
								}
								if took > worst {
									worst, where = took, fmt.Sprintf("network=%s yield=%s observe=%s fingerprint=%s send=%s activate=%s healthyFirst=%t state=%s class=%s check=%d action=%s",
										net.name, o.yieldTime, o.observeTime, o.fingerprintTime, o.sendTime, o.activateTime, healthyFirst, obs.State, obs.ErrorClass, i, r.Action)
								}
							}
						}
					}
				}
				t.Logf("%d checks; longest %s of a %s limit (%s)", runs, worst, limit, where)
				if !idleActions[net.wants] {
					t.Errorf("no idle check ended in %q: %v", net.wants, idleActions)
				}
				if worst > limit {
					t.Fatalf("a check took %s, over its hard limit of %s: %s", worst, limit, where)
				}
			})
		}
	}
}

func TestDueHandoffRunsBeforeScheduledProbes(t *testing.T) {
	o := newOutage(t, 2)
	o.cfg.FallbackSet.Redundancy.MinHealthy = 1
	p := o.primary(decide.Observation{State: decide.Idle})
	o.probeUp["fallback-2"] = true
	o.next(t, 0)
	if r, _ := o.next(t, 1); r.Redundancy == nil || !r.Redundancy.Meets {
		t.Fatalf("fallback-2 not confirmed: %+v", r)
	}
	o.probeCalls = nil
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	r, took := o.next(t, 5*6)
	if r.Action != "handoff" || r.Target != "fallback-2" || took > time.Minute {
		t.Fatalf("%+v took=%s", r, took)
	}
	if len(o.probeCalls) != 1 || !strings.HasPrefix(o.probeCalls[0], "fallback-2:exact:") {
		t.Fatalf("a scheduled probe ran before the handoff: %v", o.probeCalls)
	}

	o2 := newOutage(t, 2)
	o2.cfg.FallbackSet.Redundancy.MinHealthy = 1
	p2 := o2.primary(decide.Observation{State: decide.Idle})
	first := healthyThenHung(t, o2)
	p2.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: t0.Add(5*time.Hour + 20*time.Minute)}
	r, _ = o2.next(t, first)
	if r.Action != "none" || len(o2.probeCalls) != 2 || !strings.Contains(strings.Join(o2.probeCalls, " "), ":scheduled:") {
		t.Fatalf("%+v probes=%v", r, o2.probeCalls)
	}
}

func TestDeferralCountSurvivesActiveChecks(t *testing.T) {
	o := newOutage(t, 2)
	o.cfg.FallbackSet.Probe.TTL = config.Duration{Duration: 1000 * time.Hour}
	o.cfg.FallbackSet.Probe.Every = config.Duration{Duration: 1000 * time.Hour}
	p := o.primary(decide.Observation{State: decide.Idle})
	first := healthyThenHung(t, o)
	sends := len(p.sent)
	o.observeTime = 175 * time.Second
	var actions []string
	for i := 0; i < 30; i++ {
		p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
		if i%2 == 1 {
			p.obs = decide.Observation{State: decide.Active}
		}
		r, _ := o.next(t, first+i)
		actions = append(actions, r.Action)
		if r.Action == "await_user" {
			break
		}
	}
	got := strings.Join(actions, ",")
	st, _ := state.Load(o.dir)
	if !strings.HasSuffix(got, "await_user") || len(actions) > 16 || len(p.sent) == sends {
		t.Fatalf("still doing nothing after %d checks: %s (deferrals %d, sends %d)", len(actions), got, st.HandoffDeferrals, len(p.sent)-sends)
	}
	o3 := newOutage(t, 2)
	p3 := o3.primary(decide.Observation{State: decide.Idle})
	first = healthyThenHung(t, o3)
	o3.observeTime = 175 * time.Second
	p3.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	o3.next(t, first)
	if st, _ := state.Load(o3.dir); st.HandoffDeferrals != 1 {
		t.Fatalf("deferrals=%d", st.HandoffDeferrals)
	}
	p3.obs = decide.Observation{State: decide.Active}
	o3.next(t, first+1)
	if st, _ := state.Load(o3.dir); st.HandoffDeferrals != 1 {
		t.Fatal("an active check cleared the deferral count")
	}
	p3.obs = decide.Observation{State: decide.Idle}
	o3.observeTime = time.Second
	o3.next(t, first+2)
	if st, _ := state.Load(o3.dir); st.HandoffDeferrals != 0 {
		t.Fatal("an idle check did not end the episode")
	}
}

func TestReportsAreBoundedOnceTheBudgetIsSpent(t *testing.T) {
	o := newOutage(t, 0)
	o.cfg.FallbackSet = nil
	o.primary(decide.Observation{State: decide.Idle})
	o.observeTime = time.Hour
	r, took, err := o.tick(t, t0)
	if err != nil || r.Action != "wake" || o.reportTypes() != "" || took != time.Hour || !strings.Contains(strings.Join(r.Warnings, "\n"), "report wake not sent") {
		t.Fatalf("%+v took=%s reports=%q %v", r, took, o.reportTypes(), err)
	}
	tk := &tick{ctx: context.Background(), res: &Result{}, opts: Options{Clock: func() time.Time { return t0 }, Reporter: report.Nop{}}, deadline: t0.Add(-time.Second)}
	sent := 0
	for i := 0; i < 6; i++ {
		if _, cancel, ok := tk.reportContext("await_user", ""); ok {
			cancel()
			sent++
		}
	}
	if sent != maxLateReports || len(tk.res.Warnings) != 3 {
		t.Fatalf("late essential reports sent=%d warnings=%v", sent, tk.res.Warnings)
	}
}

func TestMissingWorktreesAreReportedAndDoNotBlockAWake(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.Repositories = []string{"/example/project"}
	p := w.primary(decide.Observation{State: decide.Idle})
	tick := func(minute int, fingerprint string, fail bool) (Result, error) {
		opts := w.opts(t0.Add(time.Duration(minute) * time.Minute))
		opts.Fingerprint = func([]string) (string, error) {
			if fail {
				return "", fmt.Errorf("fictional unreadable repository")
			}
			return fingerprint, nil
		}
		return Tick(context.Background(), w.cfg, opts)
	}
	const all = "kg3|m=0|aaaaaaaaaaaaaaaa=100.c.1111|bbbbbbbbbbbbbbbb=100.c.2222"
	const oneGone = "kg3|m=1|aaaaaaaaaaaaaaaa=100.c.1111"
	if r, err := tick(0, all, false); err != nil || r.Action != "wake" || r.MissingWorktrees != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	progressAt := func() time.Time { st, _ := state.Load(w.dir); return st.LastProgressAt }
	baseline := progressAt()
	r, err := tick(10, oneGone, false)
	if err != nil || r.Action != "wake" || len(p.sent) != 2 || r.MissingWorktrees != 1 || !strings.Contains(strings.Join(r.Warnings, "\n"), "git worktree prune") {
		t.Fatalf("%+v %v", r, err)
	}
	if !progressAt().Equal(baseline) {
		t.Fatal("a missing worktree counted as progress")
	}
	if _, err := tick(20, all, false); err != nil || !progressAt().Equal(baseline) {
		t.Fatalf("a returning worktree counted as progress: %v", err)
	}
	if _, err := tick(30, "kg3|m=0|aaaaaaaaaaaaaaaa=100.c.9999|bbbbbbbbbbbbbbbb=100.c.2222", false); err != nil || !progressAt().Equal(t0.Add(30*time.Minute)) {
		t.Fatalf("progress was lost: %v", err)
	}
	const changed = "kg3|m=0|aaaaaaaaaaaaaaaa=100.c.9999|bbbbbbbbbbbbbbbb=100.c.2222"
	for i, tc := range []struct {
		added    string
		progress bool
	}{
		{"|cccccccccccccccc=100.c.3333", false},
		{"|cccccccccccccccc=50.c.3333", false},
		{"|cccccccccccccccc=101.c.3333", true},
		{"|cccccccccccccccc=100.d.3333", true},
	} {
		at := 40 + 20*i
		if _, err := tick(at, changed, false); err != nil {
			t.Fatal(err)
		}
		before := progressAt()
		if _, err := tick(at+10, changed+tc.added, false); err != nil || progressAt().Equal(before) == tc.progress {
			t.Fatalf("new worktree %s: progress=%t, want %t (%v)", tc.added, !progressAt().Equal(before), tc.progress, err)
		}
	}
	sent := len(p.sent)
	r, err = tick(200, "", true)
	if err == nil || r.Action != "none" || len(p.sent) != sent || !r.Recorded || r.Outcome != "failed" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestHandoffReliesOnEvidenceInsideItsTTL(t *testing.T) {
	o := newOutage(t, 2)
	p := o.primary(decide.Observation{State: decide.Idle})
	first := healthyThenHung(t, o, "fallback-2")
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	r, _ := o.next(t, first)
	if r.Action != "handoff" || r.Target != "fallback-1" || len(o.probeCalls) != 1 {
		t.Fatalf("%+v probes=%v", r, o.probeCalls)
	}
}

func TestFailedHandoffProbesHeldBackFallbacksBeforeReprompting(t *testing.T) {
	o := newOutage(t, 3)
	o.cfg.FallbackSet.Redundancy.MinHealthy = 1
	p := o.primary(decide.Observation{State: decide.Idle})
	o.probeUp["fallback-1"] = true
	o.next(t, 0)
	o.next(t, 1)
	sends := len(p.sent)
	o.probeUp["fallback-1"], o.probeUp["fallback-2"], o.probeFast["fallback-1"] = false, true, true
	o.probeCalls = nil
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	r, took := o.next(t, 30)
	st, _ := state.Load(o.dir)
	if r.Action != "none" || !strings.HasPrefix(r.Reason, decide.HandoffDeferredReason) || !strings.Contains(r.Reason, "held back for them") ||
		len(p.sent) != sends || st.Reprompts != 0 || st.HandoffDeferrals != 1 || took > 4*time.Minute+30*time.Second {
		t.Fatalf("%+v reprompts=%d deferrals=%d took=%s", r, st.Reprompts, st.HandoffDeferrals, took)
	}
	calls := strings.Join(o.probeCalls, " ")
	if !strings.HasPrefix(calls, "fallback-1:exact:") || !strings.Contains(calls, "fallback-2:scheduled:") {
		t.Fatalf("probes: %s", calls)
	}
	if r.Redundancy == nil || len(r.Redundancy.Healthy) != 1 || r.Redundancy.Healthy[0] != "fallback-2" {
		t.Fatalf("redundancy not re-evaluated: %+v", r.Redundancy)
	}
	if r, _ := o.next(t, 31); r.Action != "handoff" || r.Target != "fallback-2" {
		t.Fatalf("next check: %+v", r)
	}
}

type droppingReporter struct {
	*outage
	dropped []string
}

func (d *droppingReporter) Dropped(e report.Event) error {
	d.dropped = append(d.dropped, e.Type)
	return nil
}

func TestReportsWithoutTimeAreLeftForTheNextCheck(t *testing.T) {
	o := newOutage(t, 0)
	o.cfg.FallbackSet = nil
	o.cfg.Loop.Report = &config.Report{Events: []string{"limit_wait", "child_error", "wake", "reprompt"}}
	o.cfg.Loop.Errors.ReportWaitAfter = config.Duration{Duration: time.Hour}
	p := o.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: t0.Add(72 * time.Hour),
		ErroredChildren: []string{"thr_child_a"}})
	rep := &droppingReporter{outage: o}
	check := func(at time.Time) Result {
		t.Helper()
		opts := o.world.opts(at)
		opts.Reporter = rep
		opts.Clock = func() time.Time { return o.clock }
		inner := opts.NewAdapter
		opts.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
			ad, err := inner(a, dir, target)
			return slowAdapter{ad, o}, err
		}
		r, err := Tick(context.Background(), o.cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	o.observeTime = time.Hour
	o.clock = t0
	r := check(t0)
	st, _ := state.Load(o.dir)
	if o.reportTypes() != "limit_wait,child_error" || st.LimitWaitReport == nil || st.ChildErrorReport == nil {
		t.Fatalf("essential reports were not sent with late slots free: %q %+v", o.reportTypes(), r.Warnings)
	}

	o2 := newOutage(t, 0)
	o2.cfg.FallbackSet = nil
	o2.cfg.Loop.Report = o.cfg.Loop.Report
	o2.cfg.Loop.Errors.ReportWaitAfter = config.Duration{Duration: time.Hour}
	o2.primary(p.obs)
	tk := &tick{ctx: context.Background(), cfg: o2.cfg, loop: o2.cfg.Loop, res: &Result{Action: "none", Target: state.Primary}, now: t0,
		opts: Options{Clock: func() time.Time { return t0 }, Reporter: rep}, deadline: t0.Add(-time.Second), lateReports: maxLateReports,
		incidentLimitWait: decide.WaitNoFallback}
	tk.st, _ = state.Load(o2.dir)
	tk.reportLongLimitWait(state.Primary, p.obs)
	tk.reportChildErrors(state.Primary, p.obs)
	saved, _ := state.Load(o2.dir)
	if tk.st.LimitWaitReport != nil || tk.st.ChildErrorReport != nil || saved.LimitWaitReport != nil || saved.ChildErrorReport != nil {
		t.Fatalf("an unsent report used its attempt: %+v %+v", tk.st.LimitWaitReport, tk.st.ChildErrorReport)
	}
	if n := strings.Count(strings.Join(tk.res.Warnings, "\n"), "put off to the next check"); n != 2 {
		t.Fatalf("warnings: %v", tk.res.Warnings)
	}
	rep.dropped = nil
	tk.report("wake", "example", nil)
	if len(rep.dropped) != 1 || rep.dropped[0] != "wake" {
		t.Fatalf("dropped: %v", rep.dropped)
	}
}
