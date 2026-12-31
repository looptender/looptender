package decide

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/evidence"
)

func TestAnUnfamiliarErrorGetsOneReprompt(t *testing.T) {
	unfamiliar := UnfamiliarError{Code: "example_new_code"}
	cap := evidence.Detail{Source: "claude_result", Code: "budget_exhausted"}
	for name, c := range map[string]struct {
		obs   Observation
		limit int
	}{
		"an unfamiliar code":           {Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: unfamiliar}, 1},
		"an unfamiliar category":       {Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: UnfamiliarError{Category: "example-new"}}, 1},
		"no code":                      {Observation{State: Error, ErrorClass: ErrUnknown}, 3},
		"a known class wins":           {Observation{State: Error, ErrorClass: ErrOverloaded, Unfamiliar: unfamiliar}, 3},
		"a refusal is not in question": {Observation{State: Error, ErrorClass: ErrRefused, Unfamiliar: unfamiliar}, 3},
		"a spending cap keeps its own": {Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: unfamiliar, Evidence: cap}, 3},
	} {
		if got := RepromptLimit(c.obs, 3); got != c.limit {
			t.Errorf("%s: %d", name, got)
		}
	}
	if got := RepromptLimit(Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: unfamiliar}, 0); got != 0 {
		t.Errorf("a configured zero was raised to %d", got)
	}
	in := Input{Obs: Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: unfamiliar}, Control: Control{Enabled: true}, InWindow: true, MaxReprompts: 3, Backoff: time.Minute, Failover: Failover{Available: true, Eligible: false}}
	if d := Decide(in); d.Action != Reprompt {
		t.Fatalf("first: %+v", d)
	}
	in.Reprompts, in.SinceLastReprompt = 1, time.Hour
	d := Decide(in)
	if d.Action != AwaitUser || d.Reason != ErrorPersistedReason || !d.EpisodeSpent || !AsksAboutUnknownError(d, in) {
		t.Fatalf("second: %+v", d)
	}
	for name, change := range map[string]func(*Input){
		"after refusals":  func(i *Input) { i.RefusalStreak = 1 },
		"after a decline": func(i *Input) { i.AfterDecline = true },
		"a known class":   func(i *Input) { i.Obs.ErrorClass = ErrNetwork },
		"a spending cap":  func(i *Input) { i.Obs.Evidence = cap },
	} {
		other := in
		change(&other)
		if AsksAboutUnknownError(d, other) {
			t.Errorf("%s: asked", name)
		}
	}
}

func TestHighestUsageReadsOnlyWindowsThatCount(t *testing.T) {
	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	windows := []UsageWindow{{Name: "five_hour", UsedPercent: 40, ResetsAt: later}, {Name: "seven_day_opus", Model: "opus", UsedPercent: 100, ResetsAt: later}, {Name: "seven_day", UsedPercent: 99, ResetsAt: now}}
	if w, ok := HighestUsage(windows, "claude-sonnet-5-5", now); !ok || w.Name != "five_hour" {
		t.Errorf("another model's window or one past its reset was read: %+v", w)
	}
	if w, ok := HighestUsage(windows, "claude-opus-5-5", now); !ok || w.Name != "seven_day_opus" {
		t.Errorf("the model's own window was left out: %+v", w)
	}
	if _, ok := HighestUsage(windows[2:], "", now); ok {
		t.Error("a window past its reset was read")
	}
	for percent, want := range map[float64]bool{98.9: false, 99: true, 100: true} {
		if LooksLikeALimit(percent, later, now) != want {
			t.Errorf("%v", percent)
		}
	}
	if LooksLikeALimit(100, now, now) {
		t.Error("a reset that has passed looks like a limit")
	}
}

func TestALimitAnswerCoversOneErrorOnce(t *testing.T) {
	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	broken := Observation{State: Error, ErrorClass: ErrUnknown}
	good := LimitAnswer{SameTarget: true, SameTurn: true, At: now.Add(-time.Minute)}
	for name, c := range map[string]struct {
		obs    Observation
		change func(*LimitAnswer)
		want   LimitAnswerVerdict
	}{
		"the same error":          {broken, func(*LimitAnswer) {}, LimitAnswerApplies},
		"a state not read":        {Observation{State: Unknown}, func(*LimitAnswer) {}, LimitAnswerWaits},
		"another turn":            {broken, func(a *LimitAnswer) { a.SameTurn = false }, LimitAnswerOver},
		"another route":           {broken, func(a *LimitAnswer) { a.SameTarget = false }, LimitAnswerOver},
		"after a send":            {broken, func(a *LimitAnswer) { a.LastSendAt = now }, LimitAnswerOver},
		"a day later":             {broken, func(a *LimitAnswer) { a.At = now.Add(-LimitAnswerFor) }, LimitAnswerOver},
		"until a later reset":     {broken, func(a *LimitAnswer) { a.At, a.ResetsAt = now.Add(-48*time.Hour), now.Add(time.Hour) }, LimitAnswerApplies},
		"a refusal":               {Observation{State: Error, ErrorClass: ErrRefused}, func(*LimitAnswer) {}, LimitAnswerOver},
		"a restriction":           {Observation{State: Error, ErrorClass: ErrRestricted}, func(*LimitAnswer) {}, LimitAnswerOver},
		"the session works again": {Observation{State: Active}, func(*LimitAnswer) {}, LimitAnswerOver},
	} {
		a := good
		c.change(&a)
		if got := ReadLimitAnswer(c.obs, a, now); got != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
