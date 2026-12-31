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
		obs Observation
		own bool
	}{
		"an unfamiliar code":           {Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: unfamiliar}, true},
		"an unfamiliar category":       {Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: UnfamiliarError{Category: "example-new"}}, true},
		"no code":                      {Observation{State: Error, ErrorClass: ErrUnknown}, false},
		"a known class wins":           {Observation{State: Error, ErrorClass: ErrOverloaded, Unfamiliar: unfamiliar}, false},
		"a refusal is not in question": {Observation{State: Error, ErrorClass: ErrRefused, Unfamiliar: unfamiliar}, false},
		"a spending cap keeps its own": {Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: unfamiliar, Evidence: cap}, false},
	} {
		if got := HasItsOwnReprompt(c.obs); got != c.own {
			t.Errorf("%s: %v", name, got)
		}
	}
	in := Input{Obs: Observation{State: Error, ErrorClass: ErrUnknown, Unfamiliar: unfamiliar}, Control: Control{Enabled: true}, InWindow: true, MaxReprompts: 3, Backoff: time.Minute, Failover: Failover{Available: true, Eligible: false}}
	if d := Decide(in); d.Action != None || d.Reason != "backing off after error" {
		t.Fatalf("before the spacing: %+v", d)
	}
	in.UnfamiliarFor, in.Reprompts, in.SinceLastReprompt = time.Minute, 3, time.Hour
	if d := Decide(in); d.Action != Reprompt {
		t.Fatalf("after three re-prompts for other errors: %+v", d)
	}
	none := in
	none.MaxReprompts = 0
	if d := Decide(none); d.Action != AwaitUser {
		t.Fatalf("a configured zero was raised: %+v", d)
	}
	in.UnfamiliarTried = true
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
	windows := []UsageWindow{{Name: "five_hour", UsedPercent: 40, ResetsAt: later}, {Name: "seven_day_opus", UsedPercent: 100, ResetsAt: later}, {Name: "seven_day", UsedPercent: 99, ResetsAt: now}}
	if w, ok := HighestUsage(windows, now); !ok || w.Name != "seven_day_opus" {
		t.Errorf("not the fullest window ahead of its reset: %+v", w)
	}
	if _, ok := HighestUsage(windows[2:], now); ok {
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
	good := LimitAnswer{SameTarget: true, SameTurn: true, SameError: true, At: now.Add(-time.Minute)}
	for name, c := range map[string]struct {
		obs    Observation
		change func(*LimitAnswer)
		want   LimitAnswerVerdict
	}{
		"the same error":          {broken, func(*LimitAnswer) {}, LimitAnswerApplies},
		"a state not read":        {Observation{State: Unknown}, func(*LimitAnswer) {}, LimitAnswerWaits},
		"another turn":            {broken, func(a *LimitAnswer) { a.SameTurn = false }, LimitAnswerOver},
		"another error":           {broken, func(a *LimitAnswer) { a.SameError = false }, LimitAnswerOver},
		"at its own reset":        {broken, func(a *LimitAnswer) { a.ResetsAt = now }, LimitAnswerOver},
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

func TestAWindowIsReadOnlyForTheModelsItCovers(t *testing.T) {
	for _, c := range []struct {
		window, model string
		applies, all  bool
	}{
		{"five_hour", "claude-opus-5-5", true, true},
		{"five_hour", "", true, true},
		{"5-hour limit", "gpt-6-astra", true, true},
		{"Weekly limit (all models)", "claude-opus-5-5", true, true},
		{"codex", "gpt-6-astra", true, true},
		{"grok-weekly", "grok-example", true, true},
		{"seven_day_opus", "claude-opus-5-5", true, false},
		{"seven_day_opus", "claude-sonnet-5-5", false, false},
		{"seven_day_opus", "", false, false},
		{"Weekly (Opus)", "claude-opus-5-5[1m]", true, false},
		{"GPT-6.2", "gpt-6-astra", false, false},
		{"codex_example_small", "gpt-6-astra", false, false},
		{"codex_example_small", "gpt-6-example-small", true, false},
		{"seven_day_oauth_apps", "claude-opus-5-5", false, false},
		{"3p-weekly", "gemini-4-pro", false, false},
	} {
		if applies, all := WindowCovers(c.window, c.model); applies != c.applies || applies && all != c.all {
			t.Errorf("%s on %q: %v %v", c.window, c.model, applies, all)
		}
	}
}

func TestEveryUnfamiliarErrorGetsItsOwnTryWithinABound(t *testing.T) {
	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	first := NextUnfamiliarTry(nil, "primary", "a", 2, now)
	if first.Spent(3) || !first.Since.Equal(now) {
		t.Fatalf("%+v", first)
	}
	sent := NextUnfamiliarTry(&first, "primary", "a", 3, later)
	if !sent.Spent(3) || !sent.Since.Equal(now) {
		t.Fatalf("after its try: %+v", sent)
	}
	other := NextUnfamiliarTry(&sent, "primary", "", 3, later)
	other = NextUnfamiliarTry(&other, "primary", "", 4, later)
	b := NextUnfamiliarTry(&other, "primary", "b", 4, later)
	if b.Spent(3) || !b.Since.Equal(later) {
		t.Fatalf("a second error got no try: %+v", b)
	}
	if again := NextUnfamiliarTry(&b, "primary", "a", 5, later); !again.Spent(3) {
		t.Fatalf("the first error got a second try: %+v", again)
	}
	c := NextUnfamiliarTry(&b, "primary", "c", 5, later)
	if c.Spent(3) || !c.Spent(2) {
		t.Fatalf("the bound is not errors.max_reprompts: %+v", c)
	}
	unsent := NextUnfamiliarTry(&first, "primary", "", 2, later)
	unsent = NextUnfamiliarTry(&unsent, "primary", "a", 3, later)
	if unsent.Spent(3) {
		t.Fatalf("another error's re-prompt was counted: %+v", unsent)
	}
	for name, u := range map[string]UnfamiliarTry{
		"another route":   NextUnfamiliarTry(&sent, "example", "a", 3, later),
		"counts reset":    NextUnfamiliarTry(&sent, "primary", "a", 0, later),
		"a person's word": NextUnfamiliarTry(new(sent.StartOver()), "primary", "a", 0, later),
	} {
		if u.Spent(3) {
			t.Errorf("%s: %+v", name, u)
		}
	}
	if again := sent.StartOver(); !again.Since.Equal(now) {
		t.Errorf("a person's try again waits out the spacing a second time: %+v", again)
	}
}

func TestErrorsTakingTurnsShareTheWait(t *testing.T) {
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	rec := NextUnfamiliarTry(nil, "primary", "a", 0, at)
	for i := 1; i <= 6; i++ {
		rec = NextUnfamiliarTry(&rec, "primary", []string{"a", "b"}[i%2], 0, at.Add(time.Duration(i)*5*time.Minute))
	}
	if !rec.Since.Equal(at) {
		t.Fatalf("the wait started over: %+v", rec)
	}
	sent := at.Add(time.Hour)
	if rec = NextUnfamiliarTry(&rec, "primary", "b", 1, sent); !rec.Since.Equal(sent) || rec.Spent(3) {
		t.Fatalf("after a send: %+v", rec)
	}
	if rec = NextUnfamiliarTry(&rec, "primary", "a", 1, sent.Add(time.Minute)); !rec.Spent(3) {
		t.Fatalf("a second try for the same error: %+v", rec)
	}
}
