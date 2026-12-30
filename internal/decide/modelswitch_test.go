package decide

import (
	"testing"
	"time"
)

var (
	switchStart = time.Date(2030, 1, 2, 15, 0, 0, 0, time.UTC)
	switchEnd   = switchStart.Add(12 * time.Hour)
)

func switchRecord(state SwitchState) SwitchRecord {
	r := SwitchRecord{
		State:       state,
		Route:       "primary",
		Provider:    "example-provider",
		Model:       SwitchPart{Set: "example-large"},
		Effort:      SwitchPart{Set: "high"},
		ConfirmedAt: switchStart,
		EndsAt:      switchEnd,
	}
	if state.Applied() {
		r.Model.Before, r.Effort.Before = "example-medium", "medium"
	}
	return r
}

func switchThread(model, effort string) ThreadOptions {
	return ThreadOptions{Read: true, State: Idle, OptionsKnown: true, Provider: "example-provider", Model: model, Reasoning: effort, Permission: "accept-edits"}
}

func switchInput(state SwitchState, at time.Time, thread ThreadOptions, change func(*ModelSwitchInput)) ModelSwitchInput {
	r := switchRecord(state)
	in := ModelSwitchInput{Control: Control{Enabled: true}, Now: at, Record: &r, Route: "primary", Thread: thread}
	if change != nil {
		change(&in)
	}
	return in
}

func TestModelSwitch(t *testing.T) {
	during, after := switchStart.Add(time.Hour), switchEnd.Add(time.Minute)
	before, set := switchThread("example-medium", "medium"), switchThread("example-large", "high")
	both, onlyModel, onlyEffort := SwitchParts{Model: true, Effort: true}, SwitchParts{Model: true}, SwitchParts{Effort: true}
	pending := func(f func(*ModelSwitchInput)) ModelSwitchInput {
		return switchInput(SwitchPending, during, before, f)
	}
	inForce := func(f func(*ModelSwitchInput)) ModelSwitchInput {
		return switchInput(SwitchInForce, during, set, f)
	}
	due := func(f func(*ModelSwitchInput)) ModelSwitchInput {
		return switchInput(SwitchInForce, after, set, f)
	}
	again := func(f func(*ModelSwitchInput)) ModelSwitchInput {
		return switchInput(SwitchRevertUnconfirmed, after, set, f)
	}
	request := func(f func(*SwitchRequest)) *SwitchRequest {
		r := &SwitchRequest{Record: switchRecord(""), Readable: true, Granted: true}
		r.Record.ConfirmedAt, r.Record.EndsAt = during, during.Add(12*time.Hour)
		if f != nil {
			f(r)
		}
		return r
	}
	asked := func(f func(*SwitchRequest)) ModelSwitchInput {
		return pending(func(in *ModelSwitchInput) { in.Record, in.Request = nil, request(f) })
	}
	carried := func(f func(*ModelSwitchInput)) ModelSwitchInput {
		return pending(func(in *ModelSwitchInput) {
			r := ReplaceSwitch(switchRecord(SwitchInForce), switchRecord(""))
			r.Model.Set = "example-other"
			in.Record, in.Thread = &r, set
			if f != nil {
				f(in)
			}
		})
	}
	busy := func(in *ModelSwitchInput) { in.Thread.State = Active }
	elsewhere := func(in *ModelSwitchInput) { in.Route = "example-fallback" }

	cases := []struct {
		name string
		in   ModelSwitchInput
		want SwitchOutcome
	}{
		{"stop wins over an apply", pending(func(in *ModelSwitchInput) { in.Control.Stop, in.Control.Paused = true, true }), SwitchOutcome{Verdict: SwitchDoStopped}},
		{"stop wins over a revert", due(func(in *ModelSwitchInput) { in.Control.Stop = true }), SwitchOutcome{Verdict: SwitchDoStopped}},
		{"stop wins over a bad request", pending(func(in *ModelSwitchInput) { in.Control.Stop, in.Request = true, &SwitchRequest{} }), SwitchOutcome{Verdict: SwitchDoStopped}},
		{"paused with an apply due", pending(func(in *ModelSwitchInput) { in.Control.Paused = true }), SwitchOutcome{Verdict: SwitchDoHeld}},
		{"paused with a revert due", due(func(in *ModelSwitchInput) { in.Control.Paused = true }), SwitchOutcome{Verdict: SwitchDoHeld}},
		{"disabled", due(func(in *ModelSwitchInput) { in.Control.Enabled = false }), SwitchOutcome{Verdict: SwitchDoHeld}},
		{"superseded", due(func(in *ModelSwitchInput) { in.Superseded = true }), SwitchOutcome{Verdict: SwitchDoHeld}},
		{"completed", due(func(in *ModelSwitchInput) { in.Control.Completed = true }), SwitchOutcome{Verdict: SwitchDoHeld}},
		{"awaiting a person", due(func(in *ModelSwitchInput) { in.Control.AwaitingUser = true }), SwitchOutcome{Verdict: SwitchDoHeld}},
		{"no record", pending(func(in *ModelSwitchInput) { in.Record = nil }), SwitchOutcome{Verdict: SwitchDoNone}},
		{"a finished record", switchInput(SwitchReverted, after, set, nil), SwitchOutcome{Verdict: SwitchDoNone}},
		{"a record with an unknown state", switchInput("example", during, before, nil), SwitchOutcome{Verdict: SwitchDoNone}},

		{"a request with no grant", asked(func(r *SwitchRequest) { r.Granted = false }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchNotGranted}},
		{"an unreadable request", asked(func(r *SwitchRequest) { *r = SwitchRequest{} }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchUnreadable}},
		{"a request at its expiry", asked(func(r *SwitchRequest) { r.Record.ConfirmedAt = during.Add(-ModelSwitchRequestTTL) }), SwitchOutcome{Verdict: SwitchDoApply, Parts: both}},
		{"a request past its expiry", asked(func(r *SwitchRequest) { r.Record.ConfirmedAt = during.Add(-ModelSwitchRequestTTL - time.Second) }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchRequestOld}},
		{"a request from the future", asked(func(r *SwitchRequest) { r.Record.ConfirmedAt = during.Add(time.Second) }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchRequestOld}},
		{"a request outside the model policy", asked(func(r *SwitchRequest) { r.Bounds.OutsidePolicy = true }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchOutsidePolicy}},
		{"a request above the effort ceiling", asked(func(r *SwitchRequest) { r.Bounds.AboveCeiling = true }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchAboveCeiling}},
		{"a request the route refuses", asked(func(r *SwitchRequest) { r.Bounds.RouteRefuses = true }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchRouteRefuses}},
		{"a request for another provider", asked(func(r *SwitchRequest) { r.Record.Provider = "example-other" }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchOtherProvider}},
		{"a pending record now outside the policy", pending(func(in *ModelSwitchInput) { in.Bounds.OutsidePolicy = true }), SwitchOutcome{Verdict: SwitchDoRefused, Refusal: SwitchOutsidePolicy}},
		{"a switch in force still ends when the policy changed", due(func(in *ModelSwitchInput) { in.Bounds.OutsidePolicy = true }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},
		{"a bad request does not delay a revert", due(func(in *ModelSwitchInput) { in.Request = &SwitchRequest{} }), SwitchOutcome{Verdict: SwitchDoRevert, Refusal: SwitchUnreadable, Parts: both}},

		{"an apply during a refusal", pending(func(in *ModelSwitchInput) { in.Refusal = true }), SwitchOutcome{Verdict: SwitchDoWaitRefusal}},
		{"a revert during a refusal", due(func(in *ModelSwitchInput) { in.Refusal = true }), SwitchOutcome{Verdict: SwitchDoWaitRefusal}},
		{"a replacement during a refusal", inForce(func(in *ModelSwitchInput) { in.Refusal, in.Request = true, request(nil) }), SwitchOutcome{Verdict: SwitchDoWaitRefusal}},

		{"pending on another route", pending(elsewhere), SwitchOutcome{Verdict: SwitchDoWaitRoute}},
		{"pending on another provider's route", pending(func(in *ModelSwitchInput) {
			elsewhere(in)
			in.Thread.Provider = "example-other"
		}), SwitchOutcome{Verdict: SwitchDoWaitRoute}},
		{"pending in a turn", pending(busy), SwitchOutcome{Verdict: SwitchDoWaitBoundary}},
		{"pending with a queued message", pending(func(in *ModelSwitchInput) { in.Thread.Queued = 1 }), SwitchOutcome{Verdict: SwitchDoWaitBoundary}},
		{"pending with a background agent", pending(func(in *ModelSwitchInput) { in.Thread.Background = 1 }), SwitchOutcome{Verdict: SwitchDoWaitBoundary}},
		{"pending with no reading of what to put back", pending(func(in *ModelSwitchInput) { in.Thread.Reasoning = "" }), SwitchOutcome{Verdict: SwitchDoWaitRead}},
		{"pending at a boundary", pending(nil), SwitchOutcome{Verdict: SwitchDoApply, Parts: both}},
		{"pending after an error", pending(func(in *ModelSwitchInput) { in.Thread.State = Error }), SwitchOutcome{Verdict: SwitchDoApply, Parts: both}},
		{"pending, model only", pending(func(in *ModelSwitchInput) { in.Record.Effort = SwitchPart{} }), SwitchOutcome{Verdict: SwitchDoApply, Parts: onlyModel}},
		{"pending on a route that sets the model per turn", pending(func(in *ModelSwitchInput) { in.SetsPerTurn, in.Thread = true, ThreadOptions{State: Idle} }), SwitchOutcome{Verdict: SwitchDoApply, Parts: both}},
		{"pending at the end time", pending(func(in *ModelSwitchInput) { in.Now = switchEnd }), SwitchOutcome{Verdict: SwitchDoExpired}},
		{"pending past the end on another route", pending(func(in *ModelSwitchInput) {
			in.Now = after
			elsewhere(in)
		}), SwitchOutcome{Verdict: SwitchDoExpired}},

		{"in force", inForce(nil), SwitchOutcome{Verdict: SwitchDoInForce}},
		{"in force in a turn", inForce(busy), SwitchOutcome{Verdict: SwitchDoInForce}},
		{"in force after a failed turn", inForce(func(in *ModelSwitchInput) { in.Thread.State = Error }), SwitchOutcome{Verdict: SwitchDoInForce}},
		{"in force, away on another route", inForce(func(in *ModelSwitchInput) {
			elsewhere(in)
			in.Thread = before
		}), SwitchOutcome{Verdict: SwitchDoWaitRoute}},
		{"in force, thread unreadable", inForce(func(in *ModelSwitchInput) { in.Thread = ThreadOptions{} }), SwitchOutcome{Verdict: SwitchDoWaitRead}},
		{"in force, model changed by hand", inForce(func(in *ModelSwitchInput) { in.Thread.Model = "example-other" }), SwitchOutcome{Verdict: SwitchDoStandDown, Parts: onlyModel}},
		{"in force, effort changed by hand", inForce(func(in *ModelSwitchInput) { in.Thread.Reasoning = "low" }), SwitchOutcome{Verdict: SwitchDoStandDown, Parts: onlyEffort}},
		{"in force, a part stood down already", inForce(func(in *ModelSwitchInput) { in.Record.Model.StoodDown, in.Thread.Model = true, "example-other" }), SwitchOutcome{Verdict: SwitchDoInForce}},
		{"an unconfirmed apply that took effect", switchInput(SwitchApplyUnconfirmed, during, set, nil), SwitchOutcome{Verdict: SwitchDoInForce}},
		{"an unconfirmed apply is not retried", switchInput(SwitchApplyUnconfirmed, during, before, nil), SwitchOutcome{Verdict: SwitchDoApplyUnconfirmed}},

		{"one second before the end", inForce(func(in *ModelSwitchInput) { in.Now = switchEnd.Add(-time.Second) }), SwitchOutcome{Verdict: SwitchDoInForce}},
		{"at the end time", inForce(func(in *ModelSwitchInput) { in.Now = switchEnd }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},
		{"a revert due in a turn", due(busy), SwitchOutcome{Verdict: SwitchDoWaitBoundary}},
		{"a revert due", due(nil), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},
		{"a revert due days late", due(func(in *ModelSwitchInput) { in.Now = switchEnd.Add(100 * time.Hour) }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},
		{"a revert due, thread unreadable", due(func(in *ModelSwitchInput) { in.Thread.OptionsKnown = false }), SwitchOutcome{Verdict: SwitchDoWaitRead}},
		{"a revert leaves a model changed by hand", due(func(in *ModelSwitchInput) { in.Thread.Model = "example-other" }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: onlyEffort}},
		{"a revert leaves a part that stood down", due(func(in *ModelSwitchInput) { in.Record.Model.StoodDown = true }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: onlyEffort}},
		{"a revert on a route that sets the model per turn", due(func(in *ModelSwitchInput) {
			in.SetsPerTurn, in.Thread = true, ThreadOptions{State: Idle}
			in.Record.Model.Before = ""
		}), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},
		{"nothing is put back with no value to put back", due(func(in *ModelSwitchInput) { in.Record.Model.Before = "" }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: onlyEffort}},
		{"no part still on the set value", due(func(in *ModelSwitchInput) { in.Thread = switchThread("example-other", "low") }), SwitchOutcome{Verdict: SwitchDoEndedLeft}},
		{"the same names on another provider are not ours", due(func(in *ModelSwitchInput) { in.Thread.Provider = "example-other" }), SwitchOutcome{Verdict: SwitchDoEndedLeft}},
		{"ended on another route", due(elsewhere), SwitchOutcome{Verdict: SwitchDoEndedElsewhere}},
		{"ended on another route, in a turn", due(func(in *ModelSwitchInput) {
			elsewhere(in)
			busy(in)
		}), SwitchOutcome{Verdict: SwitchDoWaitBoundary}},
		{"an unconfirmed apply is put back at the end", switchInput(SwitchApplyUnconfirmed, after, set, nil), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},
		{"an unconfirmed apply that never took effect", switchInput(SwitchApplyUnconfirmed, after, before, nil), SwitchOutcome{Verdict: SwitchDoEndedLeft}},

		{"an unconfirmed revert", again(nil), SwitchOutcome{Verdict: SwitchDoRevertAgain, Parts: both}},
		{"an unconfirmed revert that landed is confirmed", again(func(in *ModelSwitchInput) { in.Thread = before }), SwitchOutcome{Verdict: SwitchDoRevertAgain, Parts: both}},
		{"an unconfirmed revert leaves a hand change", again(func(in *ModelSwitchInput) { in.Thread.Model = "example-other" }), SwitchOutcome{Verdict: SwitchDoRevertAgain, Parts: onlyEffort}},
		{"an unconfirmed revert before the end time", again(func(in *ModelSwitchInput) { in.Now = during }), SwitchOutcome{Verdict: SwitchDoRevertAgain, Parts: both}},
		{"an unconfirmed revert in a turn", again(busy), SwitchOutcome{Verdict: SwitchDoWaitBoundary}},
		{"an unconfirmed revert just under a day", again(func(in *ModelSwitchInput) { in.Now = switchEnd.Add(ModelSwitchUnconfirmedFor - time.Second) }), SwitchOutcome{Verdict: SwitchDoRevertAgain, Parts: both}},
		{"an unconfirmed revert after a day", again(func(in *ModelSwitchInput) { in.Now = switchEnd.Add(ModelSwitchUnconfirmedFor) }), SwitchOutcome{Verdict: SwitchDoStandDownUnconfirmed}},

		{"a new request while one is in force", inForce(func(in *ModelSwitchInput) { in.Request = request(nil) }), SwitchOutcome{Verdict: SwitchDoReplace}},
		{"a new request while one is pending", pending(func(in *ModelSwitchInput) { in.Request = request(nil) }), SwitchOutcome{Verdict: SwitchDoReplace}},
		{"a new request after one finished", switchInput(SwitchReverted, during, before, func(in *ModelSwitchInput) { in.Request = request(nil) }), SwitchOutcome{Verdict: SwitchDoApply, Parts: both}},
		{"a replacement is applied", carried(nil), SwitchOutcome{Verdict: SwitchDoApply, Parts: both}},
		{"a replacement that never applied puts back the first", carried(func(in *ModelSwitchInput) { in.Now = after }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},
		{"a replacement refused later puts back the first", carried(func(in *ModelSwitchInput) { in.Bounds.OutsidePolicy = true }), SwitchOutcome{Verdict: SwitchDoRevert, Refusal: SwitchOutsidePolicy, Parts: both}},
		{"a replacement whose apply is unconfirmed puts back the first", carried(func(in *ModelSwitchInput) { in.Record.State, in.Now = SwitchApplyUnconfirmed, after }), SwitchOutcome{Verdict: SwitchDoRevert, Parts: both}},

		{"the clock ran backwards before an apply", pending(func(in *ModelSwitchInput) { in.Now = switchStart.Add(-time.Second) }), SwitchOutcome{Verdict: SwitchDoNone}},
		{"the clock ran backwards in force", inForce(func(in *ModelSwitchInput) { in.Now = switchStart.Add(-time.Second) }), SwitchOutcome{Verdict: SwitchDoNone}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ModelSwitch(c.in); got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestReplaceSwitchKeepsTheFirstBeforeValues(t *testing.T) {
	first := switchRecord(SwitchInForce)
	next := switchRecord("")
	next.Model.Set, next.Effort = "example-other", SwitchPart{}
	next.EndsAt = switchEnd.Add(time.Hour)

	got := ReplaceSwitch(first, next)
	want := next
	want.State = SwitchPending
	want.Model = SwitchPart{Set: "example-other", Before: "example-medium", Replaced: "example-large"}
	want.Effort = SwitchPart{Set: "high", Before: "medium", Replaced: "high"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	third := next
	third.Model.Set = "example-small"
	want.Model.Set = "example-small"
	if got := ReplaceSwitch(got, third); got != want {
		t.Fatalf("a third switch: got %+v, want %+v", got, want)
	}

	plain := next
	plain.State = SwitchPending
	for name, f := range map[string]func(*SwitchRecord){
		"never applied": func(r *SwitchRecord) { *r = switchRecord(SwitchPending) },
		"another route": func(r *SwitchRecord) { r.Route = "example-fallback" },
		"finished":      func(r *SwitchRecord) { r.State = SwitchReverted },
		"stood down":    func(r *SwitchRecord) { r.Model.StoodDown, r.Effort.StoodDown = true, true },
	} {
		r := switchRecord(SwitchInForce)
		f(&r)
		if got := ReplaceSwitch(r, next); got != plain {
			t.Errorf("%s: got %+v, want %+v", name, got, plain)
		}
	}
}
