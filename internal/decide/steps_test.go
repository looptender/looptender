package decide

import (
	"testing"
	"time"
)

func TestLimitNeedsAStepOnlyAtAStructuredLimitWithAFarReset(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	limited := Observation{State: Error, ErrorClass: ErrRateLimit}
	near, far, past := limited, limited, limited
	near.ResetsAt, far.ResetsAt, past.ResetsAt = now.Add(10*time.Minute), now.Add(3*time.Hour), now.Add(-time.Hour)
	for name, c := range map[string]struct {
		o       Observation
		refused int
		want    bool
	}{
		"no reset reported": {limited, 0, true},
		"far reset":         {far, 0, true},
		"reset has passed":  {past, 0, true},
		"near reset":        {near, 0, false},
		"after a refusal":   {far, 1, false},
		"unknown":           {Observation{State: Error, ErrorClass: ErrUnknown}, 0, false},
		"refused":           {Observation{State: Error, ErrorClass: ErrRefused}, 0, false},
		"restricted":        {Observation{State: Error, ErrorClass: ErrRestricted}, 0, false},
		"sign-in":           {Observation{State: Error, ErrorClass: ErrAuth}, 0, false},
		"idle":              {Observation{State: Idle, ErrorClass: ErrRateLimit}, 0, false},
	} {
		if got := LimitNeedsAStep(c.o, now, 30*time.Minute, c.refused); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestStepRechecksAreSpacedAndNeverFollowARefusal(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := ReturnPolicy{RetryEvery: 30 * time.Minute, RetryMax: 4 * time.Hour}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	for name, c := range map[string]struct {
		c    StepChecks
		want bool
	}{
		"never checked":              {StepChecks{}, true},
		"passed long ago":            {StepChecks{LastAt: ago(9 * time.Hour)}, true},
		"failed just now":            {StepChecks{LastAt: ago(10 * time.Minute), Failed: 1}, false},
		"failed half an hour ago":    {StepChecks{LastAt: ago(30 * time.Minute), Failed: 1}, true},
		"failed twice":               {StepChecks{LastAt: ago(30 * time.Minute), Failed: 2}, false},
		"failed often":               {StepChecks{LastAt: ago(4 * time.Hour), Failed: 9}, true},
		"its reset passed since":     {StepChecks{LastAt: ago(10 * time.Minute), ResetsAt: ago(time.Minute), Failed: 3}, true},
		"an older reset":             {StepChecks{LastAt: ago(10 * time.Minute), ResetsAt: ago(time.Hour), Failed: 1}, false},
		"refused, however long ago":  {StepChecks{LastAt: ago(99 * time.Hour), Failed: 1, Declined: true}, false},
		"a far reset does not block": {StepChecks{LastAt: ago(time.Hour), ResetsAt: now.Add(90 * time.Hour), Failed: 1}, true},
	} {
		if got := StepRecheckDue(p, c.c, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	first := ReturnRoute{ID: "primary", LeftAt: ago(20 * time.Minute)}
	if FirstStepDue(p, time.Time{}, first, now) {
		t.Error("the first route was due too soon after the loop left it")
	}
	first.LeftAt = ago(time.Hour)
	if !FirstStepDue(p, time.Time{}, first, now) {
		t.Error("the first route was not due")
	}
	first.Failed, first.LastTry = 1, ago(5*time.Minute)
	if FirstStepDue(p, time.Time{}, first, now) {
		t.Error("the first route was tried again too soon")
	}
	first.LastTry, first.Skip = time.Time{}, "held"
	if FirstStepDue(p, time.Time{}, first, now) {
		t.Error("a held first route was due")
	}
	first.Skip, first.Failed, first.ResetsAt = "", 0, now.Add(time.Minute)
	if FirstStepDue(p, time.Time{}, first, now) {
		t.Error("the first route was due before its known reset")
	}
	if first.ResetsAt = now; !FirstStepDue(p, time.Time{}, first, now) {
		t.Error("the first route was not due at its reset")
	}
}

func TestAStepRestsLongerEachTimeItIsLeftAtALimit(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := ReturnPolicy{RetryEvery: 30 * time.Minute, RetryMax: 4 * time.Hour}
	if !StepRested(p, LimitLeave{}, now) {
		t.Fatal("a step that was never left rests")
	}
	var l LimitLeave
	at := now
	for i, rest := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 4 * time.Hour} {
		l = l.Again(at, time.Time{}, "")
		if l.Times != i+1 || StepRested(p, l, at.Add(rest-time.Second)) || !StepRested(p, l, at.Add(rest)) {
			t.Fatalf("leave %d does not rest for %s: %+v", i+1, rest, l)
		}
		at = at.Add(rest)
	}
	if l = l.Again(at.Add(LimitLeaveMemory), time.Time{}, ""); l.Times != 1 {
		t.Fatalf("a leave a day later counts from %d", l.Times)
	}
	if l = (LimitLeave{Times: 4}).Again(now, now.Add(time.Hour), ""); StepRested(p, l, now.Add(time.Minute)) || !StepRested(p, l, now.Add(time.Hour)) {
		t.Fatal("a step is usable again at the reset it reported")
	}
}

func TestALimitIsWaitedOutOnlyBeforeTheNextSend(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	at := func(class ErrorClass, reset time.Time) Observation {
		return Observation{State: Error, ErrorClass: class, ResetsAt: reset}
	}
	for name, c := range map[string]struct {
		o    Observation
		sent time.Time
		want bool
	}{
		"reset passed since the last send": {at(ErrRateLimit, ago(time.Minute)), ago(time.Hour), true},
		"reset is now":                     {at(ErrRateLimit, now), ago(time.Hour), true},
		"never sent":                       {at(ErrRateLimit, ago(time.Minute)), time.Time{}, true},
		"sent after the reset":             {at(ErrRateLimit, ago(time.Hour)), ago(time.Minute), false},
		"reset ahead":                      {at(ErrRateLimit, now.Add(time.Minute)), ago(time.Hour), false},
		"no reset":                         {at(ErrRateLimit, time.Time{}), ago(time.Hour), false},
		"another error":                    {at(ErrUnknown, ago(time.Minute)), ago(time.Hour), false},
	} {
		if got := LimitWaitedOut(c.o, c.sent, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestAWaitedOutLimitRepromptsBeforeAHandoff(t *testing.T) {
	m := time.Minute
	in := Input{Control: Control{Enabled: true}, InWindow: true, MaxReprompts: 3, Backoff: 10 * m, SinceLastReprompt: time.Hour,
		Obs:      Observation{State: Error, ErrorClass: ErrRateLimit},
		Failover: Failover{Eligible: true, Available: true, WaitIfResetWithin: 30 * m, WaitedOut: true}}
	for name, c := range map[string]struct {
		change func(*Input)
		action Action
	}{
		"waited out":                  {func(*Input) {}, Reprompt},
		"after every other re-prompt": {func(i *Input) { i.Reprompts = 3 }, Reprompt},
		"within the backoff":          {func(i *Input) { i.Reprompts, i.SinceLastReprompt = 1, m }, None},
		"not waited out":              {func(i *Input) { i.Failover.WaitedOut = false }, Handoff},
		"stopped":                     {func(i *Input) { i.Control.Stop = true }, None},
	} {
		next := in
		c.change(&next)
		if d := Decide(next); d.Action != c.action {
			t.Errorf("%s: %+v", name, d)
		}
	}
}

func TestACheckedResetCountsOnlyForThisStay(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	left, old, reset := now.Add(-time.Hour), now.Add(-30*time.Minute), now.Add(20*time.Minute)
	r := ReturnRoute{ID: "primary", LeftAt: left, ResetsAt: old, LastTry: now}
	for name, c := range map[string]struct {
		checked, reset, want time.Time
	}{
		"the last check":                    {now, reset, reset},
		"a check before the last try":       {now.Add(-time.Minute), reset, old},
		"a check from before the loop left": {left.Add(-time.Minute), reset, old},
		"a reset already past":              {now, old, old},
	} {
		if got := ResetFromCheck(r, now, c.checked, c.reset); !got.Equal(c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}
