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
	if !StepRested(p, ReturnRoute{}, now) || StepRested(p, ReturnRoute{LeftAt: ago(time.Minute)}, now) || !StepRested(p, ReturnRoute{LeftAt: ago(time.Hour)}, now) {
		t.Error("a step left at a limit rests for half an hour")
	}
	if CheckSeesLimits("grok") || CheckSeesLimits("acp") || CheckSeesLimits("command") || !CheckSeesLimits("claude") || !CheckSeesLimits("codex") {
		t.Error("which checks see limits")
	}
}
