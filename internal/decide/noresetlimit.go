package decide

import "time"

type LimitStrike struct {
	Model  string    `json:"model"`
	Turn   string    `json:"turn"`
	At     time.Time `json:"at"`
	SeenAt time.Time `json:"seenAt"`
}

const NoResetMemory = 48 * time.Hour

const NoResetWaitReason = "backing off after a usage limit with no reported reset"

func CountLimit(s *LimitStrike, model, turn string, now time.Time, backoff time.Duration) (next LimitStrike, wait time.Duration, again bool) {
	if s == nil || s.Model != model || now.Before(s.SeenAt) || now.Sub(s.SeenAt) > NoResetMemory {
		return LimitStrike{Model: model, Turn: turn, At: now, SeenAt: now}, backoff, false
	}
	next = *s
	if s.Turn != turn && s.SeenAt.Sub(s.At) >= backoff {
		return next, 0, true
	}
	next.Turn, next.SeenAt = turn, now
	return next, max(0, backoff-now.Sub(s.At)), false
}

var noResetRetries = []time.Duration{5 * time.Minute, 15 * time.Minute, 45 * time.Minute, 2 * time.Hour, 6 * time.Hour}

func NoResetRetryAfter(tries int) time.Duration {
	return noResetRetries[min(max(tries, 0), len(noResetRetries)-1)]
}

func StepBeforeHandoff(d Decision, o Observation, weakerModel bool) bool {
	return weakerModel && o.NoResetLimit && d.Action == Handoff && d.Reason == handoffReason(o)
}
