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
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/netretry"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestOutageDoesNotSpendRepromptsOrProbes(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.Errors.MaxReprompts = 3
	for _, c := range w.cfg.FallbackSet.Candidates {
		w.probeOK[c.ID] = false
	}
	online, checks := false, 0
	retrying := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Retrying: true, RetryKnown: true}
	expired := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, RetryKnown: true, RetryExpired: true}
	p := w.primary(decide.Observation{State: decide.Active, ErrorClass: decide.ErrUnknown, Retrying: true, RetryKnown: true})
	clock := func(h, m int) time.Time { return time.Date(2030, 3, 4, h, m, 0, 0, time.UTC) }
	for i, c := range []struct {
		at        time.Time
		obs       decide.Observation
		online    bool
		action    string
		reason    string
		reprompts int
	}{
		{clock(4, 50), p.obs, false, "none", "provider is retrying the turn", 0},
		{clock(5, 0), retrying, false, "none", "provider is retrying the turn", 0},
		{clock(5, 20), expired, false, "none", decide.NetworkDownReason, 0},
		{clock(5, 30), expired, false, "none", decide.NetworkDownReason, 0},
		{clock(5, 45), expired, false, "none", decide.NetworkDownReason, 0},
		{clock(6, 1), expired, false, "none", decide.NetworkDownReason, 0},
		{clock(7, 10), expired, true, "reprompt", "error: unknown", 1},
		{clock(7, 20), decide.Observation{State: decide.Active}, true, "none", "active", 1},
	} {
		p.obs, online = c.obs, c.online
		before := checks
		opts := w.opts(c.at)
		opts.Online = func(context.Context) bool { checks++; return online }
		r, err := Tick(context.Background(), w.cfg, opts)
		st, _ := state.Load(w.dir)
		if err != nil || r.Action != c.action || r.Reason != c.reason || st.Reprompts != c.reprompts || r.Outcome != "succeeded" {
			t.Fatalf("check %d (%s): %+v reprompts=%d %v", i, c.at.Format("15:04"), r, st.Reprompts, err)
		}
		if checks-before > 1 {
			t.Fatalf("check %d: connectivity checked %d times", i, checks-before)
		}
		if down := r.Network == "down"; down != !c.online || st.NetworkDownSince.IsZero() == !c.online && i < 7 {
			t.Fatalf("check %d: network=%q since=%v", i, r.Network, st.NetworkDownSince)
		}
		if !c.online {
			for _, probe := range r.Probes {
				if probe.Skipped != "network_down" {
					t.Fatalf("check %d: probe ran into the dead network: %+v", i, probe)
				}
			}
		}
	}
	if len(p.sent) != 1 || len(w.probes) != 2 {
		t.Fatalf("sends=%d probes=%v", len(p.sent), w.probes)
	}
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("the outage ended in a hold")
	}
	reg, _ := health.Load(w.dir)
	for _, id := range reg.IDs() {
		if e := reg.Candidates[id]; e.Last == nil || !e.Last.At.Equal(clock(7, 10)) {
			t.Fatalf("%s: a probe was recorded during the outage: %+v", id, e.Last)
		}
	}
	j, _ := incident.Load(w.dir)
	var causes []string
	var waiting *incident.Record
	for i, r := range j.Records {
		if len(causes) == 0 || causes[len(causes)-1] != r.Cause {
			causes = append(causes, r.Cause)
		}
		if r.Cause == "network_down" && waiting == nil {
			waiting = &j.Records[i]
		}
	}
	if got := strings.Join(causes, ","); got != "retrying,network_down,other,active" {
		t.Fatal(got)
	}
	if e := waiting.Decisions.Evaluations; len(e) != 2 || e[1].Stage != "network_down" || e[0].Action != "reprompt" || e[1].Action != "none" {
		t.Fatalf("%+v", e)
	}
}

func TestConnectivityIsCheckedOnlyWhenNeeded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		obs    decide.Observation
		checks int
		action string
	}{
		{"idle wake", decide.Observation{State: decide.Idle}, 1, "none"},
		{"idle with messages queued", decide.Observation{State: decide.Idle, Queued: 1}, 0, "none"},
		{"active", decide.Observation{State: decide.Active}, 0, "none"},
		{"provider retrying", decide.Observation{State: decide.Error, Retrying: true}, 0, "none"},
		{"queued after error", decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Queued: 1}, 0, "none"},
		{"error re-prompt", decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, 1, "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(tc.obs)
			checks := 0
			opts := w.opts(t0)
			opts.Online = func(context.Context) bool { checks++; return false }
			r, err := Tick(context.Background(), w.cfg, opts)
			if err != nil || checks != tc.checks || r.Action != tc.action || (tc.action == "none" && len(p.sent) != 0) {
				t.Fatalf("%+v checks=%d %v", r, checks, err)
			}
		})
	}
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
	if r := runTick(t, w, t0); r.Action != "reprompt" || len(p.sent) != 1 || r.Network != "" {
		t.Fatalf("%+v", r)
	}
	for _, kind := range []string{"stop", "pause"} {
		w := newWorld(t, true, false)
		w.primary(decide.Observation{State: decide.Active})
		control.Update(w.dir, func(f *control.File) { f.Stop, f.Paused = kind == "stop", kind == "pause" })
		opts := w.opts(t0)
		opts.Online = func(context.Context) bool { t.Fatalf("%s checked connectivity", kind); return false }
		if _, err := Tick(context.Background(), w.cfg, opts); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOutageDoesNotHoldAnErroredSession(t *testing.T) {
	for _, tc := range []struct {
		name      string
		obs       decide.Observation
		reprompts int
		offline   string
		online    string
		checks    int
	}{
		{"re-prompt cap spent", decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, 2, "none", "await_user", 1},
		{"auth error", decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}, 0, "none", "await_user", 1},
		{"child waiting on a person", decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, AwaitingChildren: []string{"thr_example_a"}}, 0, "await_user", "await_user", 0},
		{"target gone", decide.Observation{State: decide.Unknown, Gone: true}, 0, "await_user", "await_user", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, up := range []bool{false, true} {
				w := newWorld(t, true, false)
				p := w.primary(tc.obs)
				if err := state.Save(w.dir, state.File{Reprompts: tc.reprompts, LastRepromptAt: t0.Add(-time.Hour), LastState: "error"}); err != nil {
					t.Fatal(err)
				}
				checks := 0
				opts := w.opts(t0)
				opts.Online = func(context.Context) bool { checks++; return up }
				r, err := Tick(context.Background(), w.cfg, opts)
				want := map[bool]string{false: tc.offline, true: tc.online}[up]
				ctl, _ := control.Load(w.dir)
				if err != nil || r.Action != want || ctl.AwaitingUser != (want == "await_user") || checks != tc.checks || len(p.sent) != 0 {
					t.Fatalf("online=%t: %+v held=%t checks=%d %v", up, r, ctl.AwaitingUser, checks, err)
				}
				if !up && want == "none" && r.Reason != decide.NetworkDownReason {
					t.Fatalf("%+v", r)
				}
			}
		})
	}
}

func probeWorld(t *testing.T, reach func() probe.Result) (*world, *fakeAdapter, func(minute int, online bool) (Result, state.File)) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Report = &config.Report{}
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.cfg.Loop.Network.VerifyAfter = config.Duration{Duration: time.Hour}
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
	check := func(minute int, online bool) (Result, state.File) {
		t.Helper()
		opts := w.opts(t0.Add(time.Duration(minute) * time.Minute))
		opts.Online = func(context.Context) bool { return online }
		opts.Probe = func(_ context.Context, c config.Candidate, tier probe.Tier, _ time.Duration) probe.Result {
			w.probes = append(w.probes, c.ID+":"+string(tier))
			return reach()
		}
		r, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := state.Load(w.dir)
		return r, st
	}
	return w, p, check
}

func TestRealOutageIsVerifiedAndWaitedOutHoweverLong(t *testing.T) {
	w, p, check := probeWorld(t, func() probe.Result { return probe.Result{ErrorClass: "unknown", Detail: "timeout", TimedOut: true} })
	reports := func() int { return strings.Count(w.reportTypes(), "network_wait") }
	for _, minute := range []int{0, 30, 59} {
		if r, st := check(minute, false); r.Action != "none" || r.Network != "down" || len(w.probes) != 0 || reports() != 0 || st.NetworkDistrusted {
			t.Fatalf("+%dm: %+v probes=%v", minute, r, w.probes)
		}
	}
	for minute := 60; minute <= 24*60; minute += 30 {
		if r, st := check(minute, false); r.Action != "none" || r.Network != "down" || st.NetworkDistrusted || st.Reprompts != 0 || len(p.sent) != 0 {
			t.Fatalf("+%dm: %+v", minute, r)
		}
	}
	if len(w.probes) != 4 || reports() != 2 {
		t.Fatalf("verification probes=%d (want 4), reports=%d", len(w.probes), reports())
	}
	for minute := 24*60 + 7*60; minute <= 21*24*60; minute += 7*60 + 13 {
		if r, st := check(minute, false); r.Action != "none" || r.Network != "down" || st.NetworkDistrusted || st.Reprompts != 0 || len(p.sent) != 0 {
			t.Fatalf("+%dm: %+v", minute, r)
		}
	}
	if n := len(w.probes); n < 8 || n > 10 || reports() != 2 {
		t.Fatalf("verification probes=%d (want about nine in three weeks), reports=%d", n, reports())
	}
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("a real outage ended in a hold")
	}
	r, st := check(21*24*60+10, true)
	if r.Action != "reprompt" || r.Network != "restored" || r.NetworkDownFor != "504h10m0s" || st.Reprompts != 1 || len(p.sent) != 1 || !st.NetworkDownSince.IsZero() {
		t.Fatalf("%+v %+v", r, st)
	}
}

func TestWrongCheckTargetIsSetAsideWhenTheProviderAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer probe.Result
	}{
		{"probe passes", probe.Result{OK: true}},
		{"provider refuses: overloaded", probe.Result{ErrorClass: "overloaded"}},
		{"provider refuses: rate limited", probe.Result{ErrorClass: "rate_limit"}},
		{"provider denies permission", probe.Result{ErrorClass: "restricted"}},
		{"provider declines the request", probe.Result{ErrorClass: "refused"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p, check := probeWorld(t, func() probe.Result { return tc.answer })
			if r, _ := check(0, false); r.Action != "none" || r.Network != "down" {
				t.Fatalf("%+v", r)
			}
			r, st := check(60, false)
			if r.Network != "down_untrusted" || !st.NetworkDistrusted || r.Action != "reprompt" || len(w.probes) != 1 ||
				!strings.Contains(strings.Join(r.Warnings, "\n"), "not believed") || strings.Contains(w.reportTypes(), "network_wait") {
				t.Fatalf("%+v probes=%v reports=%s", r, w.probes, w.reportTypes())
			}
			var actions []string
			for _, minute := range []int{70, 80, 90} {
				r, _ := check(minute, false)
				actions = append(actions, r.Action)
			}
			if got := strings.Join(actions, ","); got != "reprompt,await_user,none" || len(p.sent) != 2 || len(w.probes) != 1 {
				t.Fatalf("%s sends=%d probes=%v", got, len(p.sent), w.probes)
			}
			control.Update(w.dir, func(f *control.File) { f.AwaitingUser = false })
			saved, _ := state.Load(w.dir)
			saved.Reprompts = 0
			if err := state.Save(w.dir, saved); err != nil {
				t.Fatal(err)
			}
			if _, st := check(100, true); st.NetworkDistrusted || !st.NetworkDownSince.IsZero() {
				t.Fatalf("%+v", st)
			}
			if r, _ := check(200, false); r.Network != "down" {
				t.Fatalf("a new outage was not believed: %+v", r)
			}
		})
	}
}

func TestDistrustEndsWhenTheSessionIsSeenHealthy(t *testing.T) {
	reachable := true
	w, p, check := probeWorld(t, func() probe.Result {
		if reachable {
			return probe.Result{OK: true}
		}
		return probe.Result{ErrorClass: "unknown", Detail: "timeout", TimedOut: true}
	})
	if w.cfg.FallbackSet != nil {
		t.Fatal("this loop is meant to have no fallbacks")
	}
	failed := p.obs
	check(0, false)
	if r, st := check(60, false); r.Network != "down_untrusted" || !st.NetworkDistrusted || r.Action != "reprompt" {
		t.Fatalf("%+v", r)
	}
	p.obs = decide.Observation{State: decide.Active}
	if _, st := check(70, false); st.NetworkDistrusted || !st.NetworkDownSince.IsZero() {
		t.Fatalf("distrust kept after the session was seen healthy: %+v", st)
	}
	sent := len(p.sent)
	reachable = false
	p.obs = failed
	for _, minute := range []int{3 * 24 * 60, 3*24*60 + 10, 3*24*60 + 70, 3*24*60 + 200} {
		if r, st := check(minute, false); r.Network != "down" || r.Action != "none" || st.NetworkDistrusted || len(p.sent) != sent {
			t.Fatalf("+%dm: a real outage was not believed: %+v", minute, r)
		}
	}
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("held offline")
	}
}

func TestProbeResultWithoutEvidenceOfConnectivityKeepsWaiting(t *testing.T) {
	for _, class := range []string{"auth", "network", "unknown"} {
		t.Run(class, func(t *testing.T) {
			w, p, check := probeWorld(t, func() probe.Result { return probe.Result{ErrorClass: class} })
			check(0, false)
			for _, minute := range []int{60, 70, 180, 190} {
				if r, st := check(minute, false); r.Action != "none" || r.Network != "down" || st.NetworkDistrusted || len(p.sent) != 0 {
					t.Fatalf("+%dm: %+v", minute, r)
				}
			}
			if len(w.probes) != 2 || strings.Count(w.reportTypes(), "network_wait") != 1 {
				t.Fatalf("probes=%v reports=%s", w.probes, w.reportTypes())
			}
		})
	}
}

func TestOutageWithoutAProbeIsReportedAndWaitedOut(t *testing.T) {
	w, p, check := probeWorld(t, func() probe.Result { return probe.Result{OK: true} })
	w.cfg.Loop.Probe = config.Probe{}
	for minute := 0; minute <= 24*60; minute += 30 {
		if r, _ := check(minute, false); r.Action != "none" || r.Network != "down" || len(w.probes) != 0 || len(p.sent) != 0 {
			t.Fatalf("+%dm: %+v", minute, r)
		}
	}
	var texts []string
	for _, e := range w.reports {
		if e.Type == "network_wait" {
			texts = append(texts, e.Text)
		}
	}
	if len(texts) != 4 || !strings.Contains(texts[0], "No probe is configured for this target") || !strings.Contains(texts[0], "looks again in 2h") || !strings.Contains(texts[3], "looks again in 16h") {
		t.Fatalf("%q", texts)
	}
}

func TestRecordedOutageIsClearedWhenTheSessionRecovers(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
	checks := 0
	online := false
	run := func(minute int, obs decide.Observation) state.File {
		p.obs = obs
		opts := w.opts(t0.Add(time.Duration(minute) * time.Minute))
		opts.Online = func(context.Context) bool { checks++; return online }
		if _, err := Tick(context.Background(), w.cfg, opts); err != nil {
			t.Fatal(err)
		}
		st, _ := state.Load(w.dir)
		return st
	}
	if st := run(0, p.obs); st.NetworkDownSince.IsZero() {
		t.Fatal("outage not recorded")
	}
	if st := run(10, decide.Observation{State: decide.Unknown}); st.NetworkDownSince.IsZero() {
		t.Fatal("an unknown observation cleared the outage")
	}
	failed := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
	run(20, failed)
	before := checks
	if st := run(25, decide.Observation{State: decide.Idle}); st.NetworkDownSince.IsZero() || checks != before+1 {
		t.Fatalf("idle, still offline: outage forgotten (checks made: %d)", checks-before)
	}
	before = checks
	if st := run(30, decide.Observation{State: decide.Idle, Queued: 1}); !st.NetworkDownSince.IsZero() || checks != before {
		t.Fatalf("idle: outage still recorded (checks made: %d)", checks-before)
	}
	run(40, failed)
	before = checks
	if st := run(50, decide.Observation{State: decide.Active}); st.NetworkDownSince.IsZero() || checks != before+1 {
		t.Fatalf("active, still offline: outage forgotten (checks made: %d)", checks-before)
	}
	online = true
	if st := run(60, decide.Observation{State: decide.Active}); !st.NetworkDownSince.IsZero() {
		t.Fatal("active, back online: outage still recorded")
	}
}

func TestKnownOutageWithholdsTheIdleWakeAndDryRunDoesNotCheck(t *testing.T) {
	w := newWorld(t, true, true)
	p := w.primary(decide.Observation{State: decide.Idle})
	checks := 0
	opts := w.opts(t0)
	opts.Online = func(context.Context) bool { checks++; return false }
	r, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || r.Action != "none" || r.Reason != decide.NetworkDownReason || len(p.sent) != 0 || checks != 1 || len(w.probes) != 0 {
		t.Fatalf("%+v sends=%d checks=%d probes=%v", r, len(p.sent), checks, w.probes)
	}
	w2 := newWorld(t, true, false)
	p2 := w2.primary(decide.Observation{State: decide.Idle})
	opts = w2.opts(t0)
	opts.DryRun = true
	opts.Online = func(context.Context) bool { t.Fatal("a dry run made the connectivity request"); return false }
	if r, err := Tick(context.Background(), w2.cfg, opts); err != nil || r.Action != "wake" || r.Network != "" || len(p2.sent) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	opts = w2.opts(t0)
	opts.Online = func(context.Context) bool { return true }
	if r, err := Tick(context.Background(), w2.cfg, opts); err != nil || r.Action != "wake" || len(p2.sent) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	w3 := newWorld(t, true, false)
	w3.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
	opts = w3.opts(t0)
	opts.DryRun = true
	opts.Online = func(context.Context) bool { t.Fatal("a dry run made the connectivity request"); return false }
	if r, err := Tick(context.Background(), w3.cfg, opts); err != nil || r.Action != "reprompt" || r.Network != "" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestDeadlinePassedWhileOfflineStillHolds(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.Deadline = t0.Add(48 * time.Hour).Format(time.RFC3339)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
	run := func(at time.Time) Result {
		opts := w.opts(at)
		opts.Online = func(context.Context) bool { return false }
		r, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := run(t0); r.Action != "none" || r.Reason != decide.NetworkDownReason {
		t.Fatalf("%+v", r)
	}
	r := run(t0.Add(21 * 24 * time.Hour))
	ctl, _ := control.Load(w.dir)
	if r.Action != "await_user" || !strings.HasPrefix(r.Reason, "loop deadline reached") || !ctl.AwaitingUser || len(p.sent) != 0 {
		t.Fatalf("%+v held=%t", r, ctl.AwaitingUser)
	}
}

func TestNoProgressTimeoutCountsOnlyTimeWorkWasPossible(t *testing.T) {
	setup := func() (*world, *fakeAdapter, func(time.Duration, bool) Result) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Progress.Repositories = []string{"/example/project"}
		w.cfg.Loop.Limits.NoProgressTimeout = config.Duration{Duration: 2 * time.Hour}
		w.cfg.Loop.Daemon.Interval = config.Duration{Duration: 10 * time.Minute}
		p := w.primary(decide.Observation{State: decide.Active})
		run := func(after time.Duration, online bool) Result {
			opts := w.opts(t0.Add(after))
			opts.Fingerprint = func([]string) (string, error) { return "same", nil }
			opts.Online = func(context.Context) bool { return online }
			r, err := Tick(context.Background(), w.cfg, opts)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		return w, p, run
	}
	held := func(r Result) bool {
		return r.Action == "await_user" && strings.HasPrefix(r.Reason, "no Git progress within")
	}

	_, _, run := setup()
	for m := 0; m < 120; m += 10 {
		if r := run(time.Duration(m)*time.Minute, true); held(r) {
			t.Fatalf("held early at +%dm", m)
		}
	}
	if r := run(2*time.Hour, true); !held(r) {
		t.Fatalf("ordinary time did not count: %+v", r)
	}

	_, _, run = setup()
	run(-30*time.Minute, true)
	run(-20*time.Minute, true)
	run(-10*time.Minute, true)
	run(0, true)
	if r := run(21*24*time.Hour, true); held(r) {
		t.Fatalf("held because the clock advanced while nothing ran: %+v", r)
	}
	for m := 10; m <= 70; m += 10 {
		if r := run(21*24*time.Hour+time.Duration(m)*time.Minute, true); held(r) {
			t.Fatalf("held before two hours of countable time, at +%dm: %+v", m, r)
		}
	}
	if r := run(21*24*time.Hour+80*time.Minute, true); !held(r) {
		t.Fatalf("the limit no longer applies after a gap: %+v", r)
	}

	_, p, run := setup()
	run(0, true)
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
	for m := 10; m <= 300; m += 10 {
		if r := run(time.Duration(m)*time.Minute, false); r.Action != "none" || r.Reason != decide.NetworkDownReason {
			t.Fatalf("+%dm offline: %+v", m, r)
		}
	}
	if r := run(310*time.Minute, true); r.Action != "reprompt" {
		t.Fatalf("first check after the outage: %+v", r)
	}
}

func TestStallClockDoesNotCountTheOutage(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.Repositories = []string{"/example/project"}
	w.cfg.Loop.Progress.MaxNudges = 3
	p := w.primary(decide.Observation{State: decide.Active})
	run := func(after time.Duration, obs decide.Observation, online bool) Result {
		t.Helper()
		p.obs = obs
		opts := w.opts(t0.Add(after))
		opts.Fingerprint = func([]string) (string, error) { return "same", nil }
		opts.Online = func(context.Context) bool { return online }
		r, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	active := decide.Observation{State: decide.Active}
	failed := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
	run(0, active, true)
	for _, h := range []int{1, 24, 71} {
		if r := run(time.Duration(h)*time.Hour, failed, false); r.Action != "none" || r.Reason != decide.NetworkDownReason {
			t.Fatalf("+%dh: %+v", h, r)
		}
	}
	back := 72 * time.Hour
	if r := run(back, active, true); r.Action != "none" || r.Reason != "active" || len(p.sent) != 0 {
		t.Fatalf("nudged for the outage: %+v", r)
	}
	if r := run(back+20*time.Minute, active, true); r.Action != "none" {
		t.Fatalf("nudged before stall_after of active time: %+v", r)
	}
	if r := run(back+30*time.Minute, active, true); r.Action != "nudge" || !strings.HasPrefix(r.Reason, "no progress for 30m") {
		t.Fatalf("an ordinary stall is no longer nudged: %+v", r)
	}
}

func TestHeldLoopClearsARecordedOutageOnlyFromTheDaemonsFinding(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hold  func(*control.File)
		holds func(control.File) bool
	}{
		{"paused", func(f *control.File) { f.Paused = true }, func(f control.File) bool { return f.Paused }},
		{"stopped", func(f *control.File) { f.Stop = true }, func(f control.File) bool { return f.Stop }},
		{"disabled", func(f *control.File) { f.Enabled = false }, func(f control.File) bool { return !f.Enabled }},
		{"awaiting user", func(f *control.File) { f.AwaitingUser = true }, func(f control.File) bool { return f.AwaitingUser }},
		{"completed", func(f *control.File) { f.Completed = true }, func(f control.File) bool { return f.Completed }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			n := newIdleNetwork(t, w, w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}))
			n.found = netretry.Unreachable
			if _, st := n.check(t, 0); st.NetworkDownSince.IsZero() || !state.NetworkSeenDownAt(n.dir).Equal(t0) || len(n.p.sent) != 0 {
				t.Fatalf("outage not recorded: since=%v seen=%v sent=%d", st.NetworkDownSince, state.NetworkSeenDownAt(n.dir), len(n.p.sent))
			}
			if _, err := control.Update(n.dir, tc.hold); err != nil {
				t.Fatal(err)
			}
			n.found = netretry.Reached
			requests, probes := n.checks, len(n.probes)
			held := func(minute int, dry bool, seenBack time.Time) (Result, state.File) {
				t.Helper()
				opts := n.opts(t0.Add(time.Duration(minute) * time.Minute))
				opts.DryRun, opts.NetworkSeenBack = dry, seenBack
				opts.CheckNetwork = func(context.Context) netretry.Finding { n.checks++; return n.found }
				opts.Probe = func(_ context.Context, c config.Candidate, tier probe.Tier, _ time.Duration) probe.Result {
					n.probes = append(n.probes, c.ID+":"+string(tier))
					return n.answer
				}
				r, err := Tick(context.Background(), n.cfg, opts)
				if err != nil {
					t.Fatal(err)
				}
				st, err := state.Load(n.dir)
				if err != nil {
					t.Fatal(err)
				}
				if n.checks != requests || len(n.probes) != probes || len(n.p.sent) != 0 || st.SendsRecorded != 0 || st.Reprompts != 0 {
					t.Fatalf("+%dm: the held check reached the network or sent: requests=%d probes=%v sent=%d recorded=%d", minute, n.checks-requests, n.probes[probes:], len(n.p.sent), st.SendsRecorded)
				}
				return r, st
			}
			for _, c := range []struct {
				name     string
				minute   int
				dry      bool
				seenBack time.Time
			}{
				{"no finding, as under an external scheduler", 90, false, time.Time{}},
				{"a finding from before the outage", 91, false, t0.Add(-time.Minute)},
				{"a dry run", 92, true, t0.Add(92 * time.Minute)},
			} {
				if r, st := held(c.minute, c.dry, c.seenBack); st.NetworkDownSince.IsZero() || r.Network != "" || !state.NetworkSeenDownAt(n.dir).Equal(t0) {
					t.Fatalf("%s: since=%v network=%q seen=%v", c.name, st.NetworkDownSince, r.Network, state.NetworkSeenDownAt(n.dir))
				}
			}
			r, st := held(93, false, t0.Add(93*time.Minute))
			if !st.NetworkDownSince.IsZero() || r.Network != "restored" || r.NetworkDownFor != "1h33m0s" || !state.NetworkSeenDownAt(n.dir).IsZero() {
				t.Fatalf("the daemon's finding: since=%v network=%q for %q seen=%v", st.NetworkDownSince, r.Network, r.NetworkDownFor, state.NetworkSeenDownAt(n.dir))
			}
			if r, st := held(95, false, t0.Add(95*time.Minute)); !st.NetworkDownSince.IsZero() || r.Network != "" {
				t.Fatalf("no outage on record: since=%v network=%q", st.NetworkDownSince, r.Network)
			}
			if ctl, _ := control.Load(n.dir); !tc.holds(ctl) {
				t.Fatalf("the control no longer holds: %+v", ctl)
			}
		})
	}
}

func TestLoopThatIsNotHeldIgnoresTheDaemonsFinding(t *testing.T) {
	w := newWorld(t, true, false)
	n := newIdleNetwork(t, w, w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}))
	n.found = netretry.Unreachable
	n.check(t, 0)
	opts := n.opts(t0.Add(5 * time.Minute))
	opts.NetworkSeenBack = opts.Now
	opts.CheckNetwork = func(context.Context) netretry.Finding { n.checks++; return netretry.Unreachable }
	r, err := Tick(context.Background(), n.cfg, opts)
	st, _ := state.Load(n.dir)
	if err != nil || st.NetworkDownSince.IsZero() || r.Network != "down" || n.checks != 2 || len(n.p.sent) != 0 || !state.NetworkSeenDownAt(n.dir).Equal(opts.Now) {
		t.Fatalf("%+v since=%v looks=%d sent=%d seen=%v %v", r, st.NetworkDownSince, n.checks, len(n.p.sent), state.NetworkSeenDownAt(n.dir), err)
	}
}
