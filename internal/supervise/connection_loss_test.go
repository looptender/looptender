package supervise

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

// R9 acceptance: after a lost connection a failed conversation comes back
// without a person and without duplicated prompts. These journeys run a BB
// target whose turn failed, a connectivity check the test switches, and
// checks spread across outages from 20 minutes to 3 weeks. A prompt is task
// text sent with a tell; a turn retry re-runs the failed turn by reference and
// adds none.

var outageLengths = []time.Duration{20 * time.Minute, 4 * time.Hour, 72 * time.Hour, 21 * 24 * time.Hour}

// connectionLoss drives one retryWorld through an outage.
type connectionLoss struct {
	*retryWorld
	t      *testing.T
	online bool
	// gate is false for a loop with no connectivity check (network.check off).
	gate bool
}

func newConnectionLoss(t *testing.T) *connectionLoss {
	t.Helper()
	w := newRetryWorld(t, decide.ErrNetwork) // max_reprompts 2, backoff 10m
	w.cfg.Loop.Limits.MaxSends = 20
	return &connectionLoss{retryWorld: w, t: t, online: true, gate: true}
}

func (c *connectionLoss) check(at time.Time) Result {
	c.t.Helper()
	opts := c.options(at)
	opts.Online = nil
	if c.gate {
		opts.Online = func(context.Context) bool { return c.online }
	}
	res, err := Tick(context.Background(), c.cfg, opts)
	if err != nil && !errors.Is(err, errLostAnswer) {
		c.t.Fatalf("check at +%s: %v", at.Sub(t0), err)
	}
	return res
}

// offlineChecks runs checks spread across [from, to) with the network down.
// Each must wait, for connectivity or for the backoff of an attempt made just
// before the outage, and spend nothing.
func (c *connectionLoss) offlineChecks(from, to time.Time, label string) {
	c.t.Helper()
	c.online = false
	retries, prompts := c.a.retries, len(c.a.sent)
	reprompts := savedState(c.t, c.dir).Reprompts
	for i := 0; i < 8; i++ {
		at := from.Add(to.Sub(from) * time.Duration(i) / 8)
		res := c.check(at)
		ctl, _ := control.Load(c.dir)
		waiting := res.Reason == decide.NetworkDownReason || res.Reason == "backing off after error"
		if res.Action != "none" || !waiting || ctl.AwaitingUser ||
			c.a.retries != retries || len(c.a.sent) != prompts || savedState(c.t, c.dir).Reprompts != reprompts {
			c.t.Fatalf("%s: offline check %d at +%s spent or held: %+v retries %d prompts %d held %t",
				label, i, at.Sub(t0), res, c.a.retries, len(c.a.sent), ctl.AwaitingUser)
		}
	}
	c.online = true
}

var errLostAnswer = errors.New("fictional: no answer from bb before the timeout")

// Outage then recovery resumes once: nothing is spent while offline, the
// first check online makes exactly one recovery, by reference, and the checks
// after it add nothing, whether BB has not started the retried turn yet or it
// is running.
func TestConnectionLossRecoversOnce(t *testing.T) {
	for _, gap := range outageLengths {
		label := fmt.Sprintf("after %s", gap)
		c := newConnectionLoss(t)
		c.offlineChecks(t0, t0.Add(gap), label)
		back := t0.Add(gap)
		res := c.check(back)
		if res.Action != "reprompt" || res.Recovery != "turn_retry" || c.a.retries != 1 || len(c.a.sent) != 0 {
			t.Fatalf("%s: first check online: %+v retries %d prompts %d", label, res, c.a.retries, len(c.a.sent))
		}
		// BB has not picked the retried turn up yet: still in error, inside the backoff.
		c.check(back.Add(time.Minute))
		// It runs.
		c.a.obs = decide.Observation{State: decide.Active}
		c.check(back.Add(3 * time.Minute))
		if c.a.retries != 1 || len(c.a.sent) != 0 {
			t.Fatalf("%s: while the retried turn runs: retries %d prompts %d", label, c.a.retries, len(c.a.sent))
		}
		// It finishes: the episode is over. An idle session may get its
		// ordinary wake, which is not a recovery.
		c.a.obs = decide.Observation{State: decide.Idle}
		if res := c.check(back.Add(20 * time.Minute)); res.Action == "reprompt" {
			t.Fatalf("%s: recovered again after the session finished: %+v", label, res)
		}
		st := savedState(t, c.dir)
		ctl, _ := control.Load(c.dir)
		if c.a.retries != 1 || st.Reprompts != 0 || ctl.AwaitingUser {
			t.Fatalf("%s: after recovery: retries %d reprompts %d held %t", label, c.a.retries, st.Reprompts, ctl.AwaitingUser)
		}
	}
}

// Outage during a send never duplicates. The network drops while a recovery
// is in flight, in each of the ways a send can be caught by it; the session
// comes back with at most the one prompt it was ever sent, and never a
// second copy of the task.
func TestConnectionLossDuringASendNeverDuplicates(t *testing.T) {
	for _, gap := range outageLengths {
		for name, tc := range map[string]struct {
			// first answers the retry made before the network drops.
			first func() (adapter.TurnRetry, error)
			// prompts is how many prompts the whole journey may send.
			prompts int
		}{
			// The retry is accepted; the retried turn fails as the network drops.
			"retried turn lost to the outage": {
				first: func() (adapter.TurnRetry, error) {
					return adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: 2}, nil
				},
				prompts: 0,
			},
			// The network drops while bb is answering: the result is lost.
			"retry answer lost": {
				first:   func() (adapter.TurnRetry, error) { return adapter.TurnRetry{}, errLostAnswer },
				prompts: 0,
			},
			// BB holds no failed turn, so the one prompt goes; its turn is
			// then lost to the outage, and BB holds that turn from now on.
			"prompted turn lost to the outage": {
				first:   func() (adapter.TurnRetry, error) { return adapter.TurnRetry{Outcome: adapter.TurnRetryNothing}, nil },
				prompts: 1,
			},
		} {
			label := fmt.Sprintf("%s, outage %s", name, gap)
			c := newConnectionLoss(t)
			c.a.answer = func(n int) (adapter.TurnRetry, error) {
				if n == 1 {
					return tc.first()
				}
				return adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: n + 1}, nil
			}
			c.check(t0)
			st := savedState(t, c.dir)
			if c.a.retries != 1 || len(c.a.sent) != tc.prompts || st.Reprompts != 1 {
				t.Fatalf("%s: the send before the outage: retries %d prompts %d reprompts %d", label, c.a.retries, len(c.a.sent), st.Reprompts)
			}
			// The session is still (or again) in error, and the network is down.
			c.offlineChecks(t0.Add(time.Minute), t0.Add(gap), label)
			back := t0.Add(gap + time.Minute)
			res := c.check(back)
			if res.Action != "reprompt" || res.Recovery != "turn_retry" || c.a.retries != 2 || len(c.a.sent) != tc.prompts {
				t.Fatalf("%s: first check online: %+v retries %d prompts %d", label, res, c.a.retries, len(c.a.sent))
			}
			c.a.obs = decide.Observation{State: decide.Active}
			c.check(back.Add(2 * time.Minute))
			c.check(back.Add(30 * time.Minute))
			if len(c.a.sent) != tc.prompts {
				t.Fatalf("%s: %d prompts sent, want %d", label, len(c.a.sent), tc.prompts)
			}
			for i, p := range c.a.sent {
				if strings.Count(p, c.cfg.Loop.Prompt) != 1 {
					t.Fatalf("%s: prompt %d carries the task %d times", label, i, strings.Count(p, c.cfg.Loop.Prompt))
				}
			}
		}
	}
}

// A long outage keeps the re-prompt count. Attempts made before the outage
// were made while the network was up, so they were real failures of this
// session, and they still count afterwards: the error episode ends only on
// evidence that the session recovered, not on time or on the network coming
// back. A session that spent k of max_reprompts before the outage gets the
// rest after it, and then the ordinary hold, raised only while online.
func TestConnectionLossLongOutageKeepsTheRepromptCount(t *testing.T) {
	for _, gap := range outageLengths {
		label := fmt.Sprintf("outage %s", gap)

		// One of two attempts spent before the outage; the retried turn fails too.
		c := newConnectionLoss(t)
		c.check(t0)
		c.offlineChecks(t0.Add(5*time.Minute), t0.Add(gap), label)
		back := t0.Add(gap + 5*time.Minute)
		if res := c.check(back); res.Action != "reprompt" || c.a.retries != 2 || savedState(t, c.dir).Reprompts != 2 {
			t.Fatalf("%s: the attempt left after the outage: %+v retries %d", label, res, c.a.retries)
		}
		res := c.check(back.Add(11 * time.Minute))
		ctl, _ := control.Load(c.dir)
		if !ctl.AwaitingUser || c.a.retries != 2 || len(c.a.sent) != 0 || strings.Count(c.reportTypes(), "await_user") != 1 {
			t.Fatalf("%s: cap spent after the outage: %+v held %t retries %d prompts %d reports %s", label, res, ctl.AwaitingUser, c.a.retries, len(c.a.sent), c.reportTypes())
		}

		// The cap was already spent when the network dropped: no hold while
		// offline, the hold on the first check online, and nothing sent.
		c = newConnectionLoss(t)
		c.check(t0)
		c.check(t0.Add(11 * time.Minute))
		if c.a.retries != 2 {
			t.Fatalf("%s: setup: retries %d", label, c.a.retries)
		}
		c.offlineChecks(t0.Add(22*time.Minute), t0.Add(gap+22*time.Minute), label+", cap spent")
		c.check(t0.Add(gap + 23*time.Minute))
		ctl, _ = control.Load(c.dir)
		if !ctl.AwaitingUser || c.a.retries != 2 || len(c.a.sent) != 0 || strings.Count(c.reportTypes(), "await_user") != 1 {
			t.Fatalf("%s, cap spent: first check online: held %t retries %d prompts %d reports %s", label, ctl.AwaitingUser, c.a.retries, len(c.a.sent), c.reportTypes())
		}
	}
}

// Control: with no connectivity check (network.check off) nothing tells the
// loop the network is down, so checks during the outage spend the cap and it
// holds before the network is back, as documented. Still no prompt is sent.
func TestConnectionLossWithoutTheCheckSpendsTheCap(t *testing.T) {
	c := newConnectionLoss(t)
	c.gate = false
	for i := 0; i < 4; i++ {
		c.check(t0.Add(time.Duration(i) * 11 * time.Minute))
	}
	ctl, _ := control.Load(c.dir)
	if !ctl.AwaitingUser || c.a.retries != 2 || len(c.a.sent) != 0 {
		t.Fatalf("held %t retries %d prompts %d", ctl.AwaitingUser, c.a.retries, len(c.a.sent))
	}
}
