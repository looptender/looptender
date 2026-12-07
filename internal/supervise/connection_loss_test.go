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

var outageLengths = []time.Duration{20 * time.Minute, 4 * time.Hour, 72 * time.Hour, 21 * 24 * time.Hour}

type connectionLoss struct {
	*retryWorld
	t      *testing.T
	online bool
	gate   bool
}

func newConnectionLoss(t *testing.T) *connectionLoss {
	t.Helper()
	w := newRetryWorld(t, decide.ErrNetwork)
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
		c.check(back.Add(time.Minute))
		c.a.obs = decide.Observation{State: decide.Active}
		c.check(back.Add(3 * time.Minute))
		if c.a.retries != 1 || len(c.a.sent) != 0 {
			t.Fatalf("%s: while the retried turn runs: retries %d prompts %d", label, c.a.retries, len(c.a.sent))
		}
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

func TestConnectionLossDuringASendNeverDuplicates(t *testing.T) {
	for _, gap := range outageLengths {
		for name, tc := range map[string]struct {
			first   func() (adapter.TurnRetry, error)
			prompts int
		}{
			"retried turn lost to the outage": {
				first: func() (adapter.TurnRetry, error) {
					return adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: 2}, nil
				},
				prompts: 0,
			},
			"retry answer lost": {
				first:   func() (adapter.TurnRetry, error) { return adapter.TurnRetry{}, errLostAnswer },
				prompts: 0,
			},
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

func TestConnectionLossLongOutageKeepsTheRepromptCount(t *testing.T) {
	for _, gap := range outageLengths {
		label := fmt.Sprintf("outage %s", gap)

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
