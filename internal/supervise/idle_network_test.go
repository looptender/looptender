package supervise

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/netretry"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

type idleNetwork struct {
	*world
	p      *fakeAdapter
	found  netretry.Finding
	answer probe.Result
	checks int
}

func newIdleNetwork(t *testing.T, w *world, p *fakeAdapter) *idleNetwork {
	t.Helper()
	w.cfg.Loop.Report = &config.Report{}
	w.cfg.Loop.Limits.MaxSends = 20
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.cfg.Loop.Network.VerifyAfter = config.Duration{Duration: time.Hour}
	return &idleNetwork{world: w, p: p, found: netretry.Reached, answer: probe.Result{ErrorClass: "network"}}
}

func idleNetworkWorld(t *testing.T) *idleNetwork {
	t.Helper()
	w := newWorld(t, true, false)
	return newIdleNetwork(t, w, w.primary(decide.Observation{State: decide.Idle}))
}

func (n *idleNetwork) check(t *testing.T, minute int) (Result, state.File) {
	t.Helper()
	opts := n.opts(t0.Add(time.Duration(minute) * time.Minute))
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
	return r, st
}

func (n *idleNetwork) spent(t *testing.T) int64 {
	t.Helper()
	used, err := state.LoadSends(n.dir)
	if err != nil {
		t.Fatal(err)
	}
	return used
}

func TestIdleWakeWaitsOutAnOutageAndSpendsNothing(t *testing.T) {
	n := idleNetworkWorld(t)
	_, first := n.check(t, 0)
	used := n.spent(t)
	if len(n.p.sent) != 1 || used == 0 {
		t.Fatalf("sends=%d used=%d", len(n.p.sent), used)
	}
	for _, found := range []netretry.Finding{netretry.Unreachable, netretry.Redirected, netretry.SignInNeeded, netretry.CommandFailed} {
		n.found = found
		for _, minute := range []int{10, 20, 30, 24 * 60} {
			before := n.checks
			r, st := n.check(t, minute)
			if r.Action != "none" || r.Reason != decide.NetworkDownReason || r.Network != "down" || n.checks != before+1 {
				t.Fatalf("%s +%dm: %+v checks=%d", found, minute, r, n.checks-before)
			}
			if len(n.p.sent) != 1 || n.spent(t) != used || !st.LastSendAttemptAt.Equal(first.LastSendAttemptAt) || st.NetworkDownSince.IsZero() {
				t.Fatalf("%s +%dm: something was spent: sends=%d used=%d %+v", found, minute, len(n.p.sent), n.spent(t), st)
			}
		}
	}
	n.found = netretry.Reached
	r, st := n.check(t, 24*60+1)
	if r.Action != "wake" || r.Network != "restored" || len(n.p.sent) != 2 || n.spent(t) != used+1 || !st.NetworkDownSince.IsZero() {
		t.Fatalf("%+v sends=%d used=%d", r, len(n.p.sent), n.spent(t))
	}
	if ctl, _ := control.Load(n.dir); ctl.AwaitingUser {
		t.Fatal("the outage ended in a hold")
	}
}

func TestIdleWakeWithTheCheckOffIsUnchanged(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	w.cfg.Loop.TickTimeout = config.Duration{Duration: config.DefaultTickTimeout}
	w.cfg.Loop.Network = config.Network{Check: "off", Command: []string{"example-command-that-must-not-run"}, Timeout: config.Duration{Duration: time.Second}}
	opts := w.opts(t0)
	opts.Online, opts.CheckNetwork = nil, nil
	r, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || r.Action != "wake" || r.Network != "" || len(p.sent) != 1 || strings.Contains(strings.Join(r.Warnings, "\n"), "connectivity") {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestInconclusiveCheckDoesNotWithholdTheIdleWake(t *testing.T) {
	n := idleNetworkWorld(t)
	n.found = netretry.Inconclusive
	r, st := n.check(t, 0)
	if r.Action != "wake" || r.Network != "" || len(n.p.sent) != 1 || !st.NetworkDownSince.IsZero() || !strings.Contains(strings.Join(r.Warnings, "\n"), "could not run") {
		t.Fatalf("%+v %+v", r, st)
	}
	n.p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
	if r, _ := n.check(t, 10); r.Action != "none" || r.Reason != decide.NetworkDownReason {
		t.Fatalf("an error re-prompt no longer waits: %+v", r)
	}
}

func TestMissingCheckCommandDoesNotWithholdTheIdleWake(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	w.cfg.Loop.TickTimeout = config.Duration{Duration: config.DefaultTickTimeout}
	w.cfg.Loop.Network = config.Network{Check: "on", Command: []string{"looptender-no-such-command-example"}, Timeout: config.Duration{Duration: 5 * time.Second}}
	opts := w.opts(t0)
	opts.Online, opts.CheckNetwork = nil, nil
	r, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || r.Action != "wake" || len(p.sent) != 1 || !strings.Contains(strings.Join(r.Warnings, "\n"), "could not run") {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestWrongCheckTargetDelaysOnlyOneIdleWake(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mut    func(*idleNetwork)
		probes int
	}{
		{"the provider answers a probe", func(n *idleNetwork) { n.answer = probe.Result{OK: true} }, 1},
		{"no probe is configured", func(n *idleNetwork) { n.cfg.Loop.Probe = config.Probe{} }, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := idleNetworkWorld(t)
			tc.mut(n)
			n.found = netretry.Unreachable
			for _, minute := range []int{0, 30, 59} {
				if r, _ := n.check(t, minute); r.Action != "none" || len(n.p.sent) != 0 {
					t.Fatalf("+%dm: %+v", minute, r)
				}
			}
			r, _ := n.check(t, 60)
			if r.Action != "wake" || r.Network != "down_untrusted" || len(n.p.sent) != 1 || !state.NetworkCheckSetAsideForWakes(n.dir) {
				t.Fatalf("the wrong target still holds the wake: %+v", r)
			}
			minute := 60
			for turn := 2; turn <= 6; turn++ {
				n.p.obs = decide.Observation{State: decide.Active}
				n.check(t, minute+10)
				n.p.obs = decide.Observation{State: decide.Idle}
				minute += 20
				if r, _ := n.check(t, minute); r.Action != "wake" || len(n.p.sent) != turn {
					t.Fatalf("turn %d waited again: %+v", turn, r)
				}
			}
			if len(n.probes) != tc.probes {
				t.Fatalf("probes=%v", n.probes)
			}
			n.found = netretry.Reached
			if n.check(t, minute+10); state.NetworkCheckSetAsideForWakes(n.dir) {
				t.Fatal("the check passed and is still set aside")
			}
			n.found = netretry.Unreachable
			if r, _ := n.check(t, minute+20); r.Action != "none" || r.Reason != decide.NetworkDownReason {
				t.Fatalf("a later outage was not believed: %+v", r)
			}
		})
	}
}

func TestACheckSetAsideForWakesStillHoldsBackRecovery(t *testing.T) {
	n := idleNetworkWorld(t)
	n.answer = probe.Result{OK: true}
	n.found = netretry.Unreachable
	n.check(t, 0)
	if r, _ := n.check(t, 60); r.Action != "wake" {
		t.Fatalf("%+v", r)
	}
	n.p.obs = decide.Observation{State: decide.Active}
	n.check(t, 70)
	n.p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
	if r, st := n.check(t, 80); r.Action != "none" || r.Reason != decide.NetworkDownReason || st.Reprompts != 0 {
		t.Fatalf("a re-prompt was spent on a check set aside only for wakes: %+v", r)
	}
}

func TestReplyQueuedDuringAnOutageIsDeliveredOnceAfterIt(t *testing.T) {
	n := idleNetworkWorld(t)
	n.found = netretry.Unreachable
	n.check(t, 0)
	queued := queueReply(t, n.dir, replyWords, primaryBinding, t0.Add(5*time.Minute))
	for _, minute := range []int{10, 20, 30} {
		if r, _ := n.check(t, minute); r.Action != "none" || r.Reason != decide.NetworkDownReason || len(n.p.sent) != 0 || len(r.Replies) != 0 {
			t.Fatalf("+%dm: %+v", minute, r)
		}
		if got := replyStatusOf(t, n.dir, queued.ID); got.Status != reply.Pending || got.Text != replyWords {
			t.Fatalf("+%dm: %+v", minute, got)
		}
	}
	n.found = netretry.Reached
	if r, _ := n.check(t, 31); r.Action != "wake" || r.Reason != decide.ReplyWakeReason || len(n.p.sent) != 1 || strings.Count(n.p.sent[0], replyWords) != 1 {
		t.Fatalf("%+v sent=%q", r, n.p.sent)
	}
	n.check(t, 200)
	for _, m := range n.p.sent[1:] {
		if strings.Contains(m, replyWords) {
			t.Fatal("the reply was delivered twice")
		}
	}
}

func TestLoopMessageWaitsForTheWakeAfterAnOutage(t *testing.T) {
	m := newMessageWorld(t, true)
	n := newIdleNetwork(t, m.world, m.p)
	m.send(t, t0)
	before := m.states(t)
	n.found = netretry.Unreachable
	for _, minute := range []int{10, 20} {
		if r, _ := n.check(t, minute); r.Action != "none" || len(m.p.sent) != 0 {
			t.Fatalf("+%dm: %+v", minute, r)
		}
	}
	if after := m.states(t); len(after) != len(before) {
		t.Fatalf("the message changed state during the outage: %v, then %v", before, after)
	}
	n.found = netretry.Reached
	n.check(t, 21)
	n.check(t, 300)
	carried := 0
	for _, text := range m.p.sent {
		carried += strings.Count(text, "[looptender:loop-messages count=1]")
	}
	if carried != 1 {
		t.Fatalf("the message was carried %d times in %d sends", carried, len(m.p.sent))
	}
}

func TestStopPauseAndHoldsWinOverAWithheldWake(t *testing.T) {
	for reason, set := range map[string]func(*control.File){
		"stop requested; session not running": func(f *control.File) { f.Stop = true },
		"paused":                              func(f *control.File) { f.Paused = true },
		"awaiting user":                       func(f *control.File) { f.AwaitingUser = true },
	} {
		t.Run(reason, func(t *testing.T) {
			n := idleNetworkWorld(t)
			n.found = netretry.Unreachable
			n.check(t, 0)
			if _, err := control.Update(n.dir, set); err != nil {
				t.Fatal(err)
			}
			before := n.checks
			for i, found := range []netretry.Finding{netretry.Unreachable, netretry.Reached, netretry.Reached} {
				n.found = found
				looks := min(i+1, 2)
				if r, _ := n.check(t, 10+i); r.Action != "none" || r.Reason != reason || len(n.p.sent) != 0 || n.checks != before+looks {
					t.Fatalf("%s: %+v checks=%d", found, r, n.checks-before)
				}
			}
		})
	}
}

func TestSwitchBackThatCannotBeProbedDoesNotWakeIntoAnOutage(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	w.cfg.FallbackSet.Candidates = w.cfg.FallbackSet.Candidates[1:]
	n := newIdleNetwork(t, w, w.primary(limited))
	n.answer = probe.Result{OK: true}
	if r, _ := n.check(t, 0); r.Action != "handoff" {
		t.Fatalf("%+v", r)
	}
	n.p.obs = decide.Observation{State: decide.Idle}
	n.found = netretry.Unreachable
	sent := map[string]int{}
	for id, a := range w.adapters {
		sent[id] = len(a.sent)
	}
	for _, minute := range []int{100, 110, 120} {
		r, _ := n.check(t, minute)
		switchBack := false
		for _, p := range r.Probes {
			switchBack = switchBack || (p.ID == state.Primary && p.Skipped == "network_down")
		}
		if !switchBack || r.Action != "none" || !strings.HasPrefix(r.Reason, decide.NetworkDownReason) {
			t.Fatalf("+%dm: %+v", minute, r)
		}
		for id, a := range w.adapters {
			if len(a.sent) != sent[id] {
				t.Fatalf("+%dm: %s was sent something", minute, id)
			}
		}
	}
}

func TestOnlyANetworkProbeFailureKeepsAWakeWaiting(t *testing.T) {
	timeout := probe.Result{ErrorClass: "unknown", Detail: "timeout", TimedOut: true}
	const threeWeeks = 21 * 24 * 60
	for _, tc := range []struct {
		name   string
		answer probe.Result
		wakeAt int
		why    string
	}{
		{"network", probe.Result{ErrorClass: "network"}, 0, "did not get through either"},
		{"auth", probe.Result{ErrorClass: "auth"}, 60, "failed (auth), which does not say"},
		{"unknown", probe.Result{ErrorClass: "unknown"}, 60, "failed (unknown), which does not say"},
		{"no class", probe.Result{}, 60, "failed (unknown), which does not say"},
		{"timeout", timeout, 180, "timed out again, which does not say"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := idleNetworkWorld(t)
			n.answer, n.found = tc.answer, netretry.Unreachable
			n.cfg.Loop.Limits.MaxSends = 1000
			first, wakes := 0, 0
			for minute := 0; minute <= threeWeeks; {
				r, _ := n.check(t, minute)
				switch r.Action {
				case "none":
					if first != 0 || r.Reason != decide.NetworkDownReason {
						t.Fatalf("+%dm: waited after the wake was released: %+v", minute, r)
					}
				case "wake":
					if wakes++; first == 0 {
						first = minute
					}
					n.p.obs = decide.Observation{State: decide.Active}
					n.check(t, minute+5)
					n.p.obs = decide.Observation{State: decide.Idle}
				default:
					t.Fatalf("+%dm: %+v", minute, r)
				}
				if minute < 240 {
					minute += 10
				} else {
					minute += 12 * 60
				}
			}
			if first != tc.wakeAt || (wakes == 0) != (tc.wakeAt == 0) || len(n.p.sent) != wakes || wakes == 1 {
				t.Fatalf("first wake at +%dm, want +%dm; %d wakes, %d sends", first, tc.wakeAt, wakes, len(n.p.sent))
			}
			var last report.Event
			for _, e := range n.reports {
				if e.Type == "network_wait" {
					last = e
				}
			}
			if !strings.Contains(last.Text, tc.why) ||
				strings.Contains(last.Text, "An idle session is woken from now on") != (tc.wakeAt != 0) ||
				strings.Contains(last.Text, "so idle wakes, ") != (tc.wakeAt == 0) {
				t.Fatalf("%q", last.Text)
			}
			if ctl, _ := control.Load(n.dir); ctl.AwaitingUser {
				t.Fatal("held")
			}
		})
	}
}

func TestALookThatNeverFitsTheCheckDoesNotHoldAWakeForGood(t *testing.T) {
	o := newOutage(t, 0)
	o.cfg.FallbackSet = nil
	o.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	o.cfg.Loop.Network.VerifyAfter = config.Duration{Duration: time.Hour}
	p := o.primary(decide.Observation{State: decide.Idle})
	o.checkNetwork, o.offline, o.observeTime = true, true, 179*time.Second
	for i := 0; i <= 12; i++ {
		r, _ := o.next(t, i)
		if want := map[bool]string{false: "none", true: "wake"}[i == 12]; r.Action != want {
			t.Fatalf("check %d: %+v", i, r)
		}
	}
	if len(o.probeCalls) != 0 || len(p.sent) != 1 {
		t.Fatalf("probes=%v sends=%d", o.probeCalls, len(p.sent))
	}
}
