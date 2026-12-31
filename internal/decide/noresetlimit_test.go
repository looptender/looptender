package decide

import (
	"testing"
	"time"
)

func TestCountLimit(t *testing.T) {
	at := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	const backoff = 10 * time.Minute
	strike := func(seen time.Duration) *LimitStrike {
		return &LimitStrike{Model: "sample", Turn: "turn-1", At: at, SeenAt: at.Add(seen)}
	}
	for name, c := range map[string]struct {
		s           *LimitStrike
		model, turn string
		after       time.Duration
		wait        time.Duration
		again       bool
		firstAt     time.Duration
	}{
		"the first":                             {nil, "sample", "turn-1", 0, backoff, false, 0},
		"the same turn, waiting":                {strike(0), "sample", "turn-1", 4 * time.Minute, 6 * time.Minute, false, 0},
		"the same turn, waited":                 {strike(0), "sample", "turn-1", 11 * time.Minute, 0, false, 0},
		"a new turn before the wait ended":      {strike(5 * time.Minute), "sample", "turn-2", 20 * time.Minute, 0, false, 0},
		"a new turn after the wait":             {strike(backoff), "sample", "turn-2", 12 * time.Minute, 0, true, 0},
		"another model":                         {strike(backoff), "specimen", "turn-2", 12 * time.Minute, backoff, false, 12 * time.Minute},
		"a new turn, but the first is long ago": {strike(backoff), "sample", "turn-2", 60 * time.Hour, backoff, false, 60 * time.Hour},
		"the clock moved back":                  {strike(backoff), "sample", "turn-2", 0, backoff, false, 0},
	} {
		next, wait, again := CountLimit(c.s, c.model, c.turn, at.Add(c.after), backoff)
		if wait != c.wait || again != c.again || !next.At.Equal(at.Add(c.firstAt)) || !again && (next.Turn != c.turn || !next.SeenAt.Equal(at.Add(c.after))) {
			t.Errorf("%s: %+v %s %v", name, next, wait, again)
		}
	}
}

func TestNoResetRetryAfterGrowsAndStops(t *testing.T) {
	want := []time.Duration{5 * time.Minute, 15 * time.Minute, 45 * time.Minute, 2 * time.Hour, 6 * time.Hour, 6 * time.Hour}
	for i, w := range want {
		if got := NoResetRetryAfter(i); got != w {
			t.Errorf("%d: %s", i, got)
		}
	}
	if NoResetRetryAfter(1000) != 6*time.Hour {
		t.Error("no upper bound")
	}
}

func TestOnlyALimitWaitsForANoResetBackoff(t *testing.T) {
	for class, want := range map[ErrorClass]Action{ErrRateLimit: None, ErrOverloaded: Reprompt, ErrUnknown: Reprompt} {
		in := Input{Obs: Observation{State: Error, ErrorClass: class}, MaxReprompts: 3, Backoff: 10 * time.Minute, NoResetWait: time.Minute}
		if d := decideError(in); d.Action != want {
			t.Errorf("%s: %+v", class, d)
		}
	}
	in := Input{Obs: Observation{State: Error, ErrorClass: ErrRateLimit}, MaxReprompts: 3, NoResetWait: time.Minute, Failover: Failover{Eligible: true, Available: true}}
	if d := decideError(in); d.Action != Handoff {
		t.Errorf("a confirmed fallback waited: %+v", d)
	}
}
