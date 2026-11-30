package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

// acceptPredecessorHoldFlag is the flag a person passes to continue a loop
// despite a control.SuccessionHold, after reading the refusal.
const acceptPredecessorHoldFlag = "--accept-predecessor-hold"

// errPredecessorHeld marks a succession refused by the guard.
var errPredecessorHeld = errors.New("the earlier loop cannot be continued by a new loop without a person")

// successionGuardInput reads what the guard judges from the earlier loop's
// own records: its control record, state record, send ledger and progress
// record, and its configured limits. No note, title or transcript is read.
func successionGuardInput(pred *config.Config, now time.Time) control.SuccessionGuardInput {
	var in control.SuccessionGuardInput
	ctl, err := control.Load(pred.Loop.StateDir)
	if err != nil {
		in.Unreadable = true
		return in
	}
	if ctl.Question != nil {
		in.QuestionKind = ctl.Question.Kind
	}
	st, err := state.Load(pred.Loop.StateDir)
	if err != nil {
		in.Unreadable = true
		return in
	}
	in.DeclineHeld = st.DeclineHeldTarget != ""
	in.RefusalStreak = st.Refusals.Streak
	limits := pred.Loop.Limits
	in.DeadlineReached = limits.DeadlineReached(now)
	if limits.MaxSends > 0 {
		used, err := state.LoadSends(pred.Loop.StateDir)
		if err != nil {
			in.Unreadable = true
			return in
		}
		in.SendLimitReached = used >= limits.MaxSends
	}
	if timeout := limits.NoProgressTimeout.Duration; timeout > 0 {
		p, err := state.LoadProgress(pred.Loop.StateDir)
		if err != nil {
			in.Unreadable = true
			return in
		}
		// Judged at the loop's own latest observation, so time in which the
		// loop was held and checked nothing does not count against it.
		in.NoProgressReached = p != nil && p.Reached(p.ObservedAt, timeout)
	}
	return in
}

// checkSuccessionGuard refuses a succession from a loop held for a refused,
// restricted or policy-blocked turn, or at a loop-wide limit, unless accept
// is set by a caller the hold-clearer rule accepts who is not on the
// successor's thread. It returns the hold that was overridden, if any.
func checkSuccessionGuard(pred, succ *config.Config, accept bool, now time.Time) (*control.SuccessionOverride, string, error) {
	code := control.SuccessionHold(successionGuardInput(pred, now))
	if code == "" {
		return nil, "", nil
	}
	if !accept {
		return nil, code, fmt.Errorf("%w: loop %s: %s. A new loop starts with fresh limits and counters and none of the earlier loop's holds, so that would start the work again past this hold. A person who has read this can continue it anyway from an ordinary terminal outside BB with %s", errPredecessorHeld, pred.Loop.Name, control.SuccessionHoldText(code), acceptPredecessorHoldFlag)
	}
	caller := os.Getenv("BB_THREAD_ID")
	if err := checkHoldClearer(pred, caller); err != nil {
		return nil, code, fmt.Errorf("%s refused: %w", acceptPredecessorHoldFlag, err)
	}
	if os.Getenv(control.SupervisedLoopVar) != "" {
		return nil, code, fmt.Errorf("%s refused: this process was started by a loop's supervisor (%s is set); a person runs it from an ordinary terminal outside BB", acceptPredecessorHoldFlag, control.SupervisedLoopVar)
	}
	if t := bbThreadOf(succ); caller != "" && t != "" && caller == t {
		return nil, code, fmt.Errorf("%s refused: BB thread %s is the new loop's own thread; a person runs it from an ordinary terminal outside BB", acceptPredecessorHoldFlag, caller)
	}
	by := "person"
	if caller != "" {
		by = caller
	}
	return &control.SuccessionOverride{Hold: code, By: by}, code, nil
}

// successionFreshText says what a new loop does not carry over from the one
// it continues. Shown in every succession preview.
const successionFreshText = "A loop that continues another starts with its own limits and counters: its send count, no-progress clock, re-prompt and nudge counts and refusal record start at zero, and its deadline is its own configuration's. The earlier loop's holds, open question and records stay on the earlier loop and are not carried; a deadline or send limit reached there is not inherited."

const refusalPredecessorHeld = "predecessor_held"

// initSuccessionGuard judges init --succeeds before anything is written.
// refused reports that init must return code.
func initSuccessionGuard(e env, o initOptions, cfg *config.Config, asJSON bool) (code int, refused bool) {
	if o.acceptPredecessorHold && o.succeeds == "" {
		e.errf("init: %s is only supported with --succeeds", acceptPredecessorHoldFlag)
		return exitUsage, true
	}
	if o.succeeds == "" {
		return exitOK, false
	}
	pred, err := config.Load(o.succeeds)
	if err != nil {
		// As before: the setup is written and the succession is reported
		// as not recorded, with how to record it.
		return exitOK, false
	}
	override, hold, err := checkSuccessionGuard(pred, cfg, o.acceptPredecessorHold, time.Now())
	if err != nil {
		e.errf("init refused, nothing written: %v", err)
		if asJSON && errors.Is(err, errPredecessorHeld) {
			_ = json.NewEncoder(e.stdout).Encode(refusedResult{SchemaVersion: 1, Outcome: "refused", Refusal: sessionRefusal{Code: refusalPredecessorHeld, OtherLoop: pred.Loop.Name, SuccessionHold: hold}})
		}
		return exitFailed, true
	}
	if override != nil {
		e.errf("warning: continuing loop %s although %s; this is recorded as accepted by %s", pred.Loop.Name, control.SuccessionHoldText(override.Hold), override.By)
	}
	return exitOK, false
}
