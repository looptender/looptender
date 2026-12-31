package decide

import (
	"testing"
	"time"
)

func TestALimitMovesPastOnlyBBsOwnQueuedRetry(t *testing.T) {
	const near, far = 20 * time.Minute, 3 * time.Hour
	limit := Observation{State: Error, ErrorClass: ErrRateLimit, Queued: 1}
	of := func(class ErrorClass) Observation {
		o := limit
		o.ErrorClass = class
		return o
	}
	ready := func(reset time.Duration) Failover {
		return Failover{Eligible: true, Available: true, ResetIn: reset, WaitIfResetWithin: 30 * time.Minute}
	}
	for name, c := range map[string]struct {
		obs    Observation
		f      Failover
		only   bool
		change func(*Input)
		want   Action
	}{
		"reset within BB's six hours":    {limit, ready(far), true, nil, Handoff},
		"no reset reported":              {limit, ready(0), true, nil, Handoff},
		"a person's message is queued":   {limit, ready(far), false, nil, None},
		"the reset is near":              {limit, ready(near), true, nil, None},
		"no fallback available":          {limit, Failover{Eligible: true, ResetIn: far, WaitIfResetWithin: 30 * time.Minute}, true, nil, None},
		"failover off for limits":        {limit, Failover{Available: true, ResetIn: far, WaitIfResetWithin: 30 * time.Minute}, true, nil, None},
		"overloaded":                     {of(ErrOverloaded), ready(0), true, nil, None},
		"unknown":                        {of(ErrUnknown), ready(0), true, nil, None},
		"a restriction":                  {of(ErrRestricted), ready(0), true, nil, None},
		"after an unrecovered refusal":   {limit, ready(far), true, func(in *Input) { in.RefusalStreak = 1 }, None},
		"the check ran out of time once": {limit, ready(far), true, func(in *Input) { in.HandoffDeferred = true }, None},
		"network down":                   {limit, ready(far), true, func(in *Input) { in.NetworkDown = true }, None},
		"paused":                         {limit, ready(far), true, func(in *Input) { in.Control.Paused = true }, None},
	} {
		in := Input{Obs: c.obs, Failover: c.f, OnlyRetryQueued: c.only, InWindow: true, MaxReprompts: 3, Backoff: 10 * time.Minute}
		in.Control.Enabled = true
		if c.change != nil {
			c.change(&in)
		}
		if d := Decide(in); d.Action != c.want {
			t.Errorf("%s: %+v", name, d)
		}
	}
}

func TestRetryReleasedNowNeedsAnEmptyQueueAndNoTurn(t *testing.T) {
	for want, all := range map[RetryRelease][]ThreadOptions{
		RetryReleased:       {{Read: true, State: Error}, {Read: true, State: Idle}},
		RetryMessageWaiting: {{Read: true, State: Error, Queued: 1}},
		RetryTurnRunning:    {{Read: true, State: Active}, {Read: true, State: Pending}, {Read: true, State: Unknown}, {Read: true, State: Active, Queued: 1}},
		RetryUnconfirmed:    {{}, {State: Error}},
	} {
		for _, o := range all {
			if got := RetryReleasedNow(o); got != want {
				t.Errorf("%+v: %s, want %s", o, got, want)
			}
		}
	}
}

func TestRetryFarEnough(t *testing.T) {
	const wait = 30 * time.Minute
	for name, c := range map[string]struct {
		reset, retry time.Duration
		want         bool
	}{
		"a far reset":                     {3 * time.Hour, 0, true},
		"a near reset":                    {wait, 3 * time.Hour, false},
		"no reset, a far retry":           {0, 3 * time.Hour, true},
		"no reset, a near retry":          {0, time.Minute, false},
		"no reset, a retry already due":   {0, -time.Minute, false},
		"no reset, the retry time unread": {0, -100 * 365 * 24 * time.Hour, false},
	} {
		if got := RetryFarEnough(Failover{ResetIn: c.reset, WaitIfResetWithin: wait}, c.retry); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
