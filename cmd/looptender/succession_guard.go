package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

// acceptPredecessorHoldFlag is the flag a person passes to continue a loop
// despite a control.SuccessionHold, after reading the refusal.
const acceptPredecessorHoldFlag = "--accept-predecessor-hold"

// errPredecessorHeld marks a succession refused by the guard.
var errPredecessorHeld = errors.New("the earlier loop cannot be continued by a new loop without a person")

// predecessorHeldError is the guard's refusal: the earlier loop and why.
type predecessorHeldError struct {
	Loop, Hold string
}

func (p *predecessorHeldError) Error() string {
	return fmt.Sprintf("%v: loop %s: %s; %s. A new loop starts with fresh limits and counters and none of the earlier loop's holds, so that would start the work again past this hold. Only a person may continue it anyway: from an ordinary terminal outside BB, with %s", errPredecessorHeld, p.Loop, control.SuccessionHoldText(p.Hold), control.SuccessionHoldRemedy(p.Hold), acceptPredecessorHoldFlag)
}

func (p *predecessorHeldError) Unwrap() error { return errPredecessorHeld }

// errOverrideNotPerson refuses the flag from anything but a person.
var errOverrideNotPerson = errors.New(acceptPredecessorHoldFlag + " is a person's: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker")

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
	in.UnknownOutcome = st.NewThreadIntent != nil || (st.ChildSuccessors != nil && st.ChildSuccessors.Intent != nil) || len(ctl.BriefHold) > 0
	in.LastStateError = st.LastState == "error"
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

// overrideByPerson reports whether this process may pass the override: a
// person at an ordinary terminal, with no BB thread identity and no loop's
// supervisor marker. Any BB thread is refused, whatever it is: the earlier
// loop's own, a lane, another coordinator, the new loop's.
func overrideByPerson() error {
	if os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != "" {
		return errOverrideNotPerson
	}
	return nil
}

// checkSuccessionGuard refuses a succession from a loop with a
// control.SuccessionHold unless accept is set by a person. It returns the
// override to record, if any. The caller holds the earlier loop's tick and
// control locks for a decision that is recorded.
func checkSuccessionGuard(pred *config.Config, accept bool, now time.Time) (*control.SuccessionOverride, error) {
	code := control.SuccessionHold(successionGuardInput(pred, now))
	if code == "" {
		return nil, nil
	}
	if !accept {
		return nil, &predecessorHeldError{Loop: pred.Loop.Name, Hold: code}
	}
	if err := overrideByPerson(); err != nil {
		return nil, err
	}
	return &control.SuccessionOverride{Hold: code, By: "person"}, nil
}

// lockPredecessor takes the earlier loop's tick lock (unless the caller
// holds it) and then its control lock, without waiting, so no check can
// raise a hold and no control write can land between the guard's reads
// and the record. A busy lock refuses with lock.ErrHeld.
func lockPredecessor(pred *config.Config, tickHeld bool) (func(), error) {
	var tick *lock.Lock
	if !tickHeld {
		t, err := lock.Acquire(pred.Loop.StateDir)
		if err != nil {
			return nil, fmt.Errorf("the earlier loop %s is being checked; nothing written, try again: %w", pred.Loop.Name, err)
		}
		tick = t
	}
	c, err := lock.AcquireNamed(pred.Loop.StateDir, lock.Control)
	if err != nil {
		if tick != nil {
			tick.Release()
		}
		return nil, fmt.Errorf("the earlier loop %s's control record is being changed; nothing written, try again: %w", pred.Loop.Name, err)
	}
	return func() {
		c.Release()
		if tick != nil {
			tick.Release()
		}
	}, nil
}

// successionFreshText says what a new loop does not carry over from the one
// it continues. Shown in every succession preview.
const successionFreshText = "A loop that continues another starts with its own limits and counters: its send count, no-progress clock, re-prompt and nudge counts and refusal record start at zero, and its deadline is its own configuration's. The earlier loop's holds, open question and records stay on the earlier loop and are not carried; a deadline or send limit reached there is not inherited."

const refusalPredecessorHeld = "predecessor_held"

// printPredecessorHeld prints init's structured refusal.
func printPredecessorHeld(e env, err error) {
	var held *predecessorHeldError
	if errors.As(err, &held) {
		_ = json.NewEncoder(e.stdout).Encode(refusedResult{SchemaVersion: 1, Outcome: "refused", Refusal: sessionRefusal{Code: refusalPredecessorHeld, OtherLoop: held.Loop, SuccessionHold: held.Hold}})
	}
}

// declaredSuccessorHold is the guard for a new loop made without
// --succeeds: when a registered loop has declared this BB thread as where
// its work continues (looptender successor), and that loop has a
// SuccessionHold, a fresh loop here would continue it unlinked. It returns
// the refusal, or nil. A declaration that a succession has overtaken is
// settled and skipped. A registry that cannot be read checks nothing.
func declaredSuccessorHold(cfg *config.Config, now time.Time) error {
	thread := bbThreadOf(cfg)
	if thread == "" {
		return nil
	}
	dir, err := registryDirectory("")
	if err != nil {
		return nil
	}
	f, err := registry.Load(dir)
	if err != nil {
		return nil
	}
	for _, entry := range f.Entries {
		c, err := config.Load(entry.ConfigPath)
		if err != nil || samePath(c.Loop.StateDir, cfg.Loop.StateDir) {
			continue
		}
		s, err := control.LoadSuccessorThread(c.Loop.StateDir)
		if err != nil || s == nil || s.Thread != thread {
			continue
		}
		if control.LoadSucceededBy(c.Loop.StateDir) != nil {
			continue
		}
		if a, _ := control.LoadArchive(c.Loop.StateDir); a != nil && a.ContinuedIn != nil {
			continue
		}
		if code := control.SuccessionHold(successionGuardInput(c, now)); code != "" {
			return &declaredSuccessorError{predecessorHeldError{Loop: c.Loop.Name, Hold: code}, thread}
		}
	}
	return nil
}

// declaredSuccessorError refuses a fresh loop on a declared successor
// thread of a held loop.
type declaredSuccessorError struct {
	predecessorHeldError
	Thread string
}

func (d *declaredSuccessorError) Error() string {
	return fmt.Sprintf("%v: BB thread %s is declared as where loop %s's work continues, and %s; %s. A fresh loop here would continue that work with fresh limits and counters and none of its holds. Continue it with --succeeds, which only a person may override, or a person clears the declaration with looptender successor --clear on loop %s", errPredecessorHeld, d.Thread, d.Loop, control.SuccessionHoldText(d.Hold), control.SuccessionHoldRemedy(d.Hold), d.Loop)
}

func (d *declaredSuccessorError) Unwrap() error { return &d.predecessorHeldError }

// initSuccessionGuard judges init before anything is written. For a setup
// that will be written with --succeeds it takes the earlier loop's locks
// and returns their release, to be called once the succession is recorded:
// the decision and the record are made under them. refused reports that
// init must return code.
func initSuccessionGuard(e env, o initOptions, cfg *config.Config, asJSON bool) (release func(), code int, refused bool) {
	release = func() {}
	if o.acceptPredecessorHold && o.succeeds == "" {
		e.errf("init: %s is only supported with --succeeds", acceptPredecessorHoldFlag)
		return release, exitUsage, true
	}
	fail := func(err error) (func(), int, bool) {
		e.errf("init refused, nothing written: %v", err)
		if asJSON {
			printPredecessorHeld(e, err)
		}
		if errors.Is(err, lock.ErrHeld) {
			return func() {}, exitSkipped, true
		}
		return func() {}, exitFailed, true
	}
	now := time.Now()
	if o.succeeds == "" {
		if err := declaredSuccessorHold(cfg, now); err != nil {
			return fail(err)
		}
		return release, exitOK, false
	}
	pred, err := config.Load(o.succeeds)
	if err != nil {
		// As before: the setup is written and the succession is reported
		// as not recorded, with how to record it.
		return release, exitOK, false
	}
	if !o.dryRun {
		r, err := lockPredecessor(pred, false)
		if err != nil {
			return fail(err)
		}
		release = r
	}
	override, err := checkSuccessionGuard(pred, o.acceptPredecessorHold, now)
	if err != nil {
		release()
		return fail(err)
	}
	if override != nil {
		e.errf("warning: continuing loop %s although %s; this is recorded as accepted by a person", pred.Loop.Name, control.SuccessionHoldText(override.Hold))
	}
	return release, exitOK, false
}

// successionOpts: accept is a person's override; tickHeld says the caller
// holds the predecessor's tick lock, locked that it holds both.
type successionOpts struct {
	accept, tickHeld, locked bool
}

// successionOverrideOp is the control incident operation an override is
// recorded under, so the timeline shows it.
const successionOverrideOp = "succession_override"

// recordSuccessionOverride records the override in the successor's
// runs.jsonl and its incident history. Best effort: the succession record
// already carries it.
func recordSuccessionOverride(succ *config.Config, from string, o control.SuccessionOverride) {
	_ = state.Append(succ.Loop.StateDir, state.Event{Loop: succ.Loop.Name, Event: "control", Action: successionOverrideOp, Reason: o.Hold, Extra: map[string]any{"from": from, "by": o.By}})
	ctl, _ := control.Load(succ.Loop.StateDir)
	gate := incident.Gate(ctl.Gate())
	now := time.Now().UTC()
	_ = incident.Append(succ.Loop.StateDir, incident.Record{Kind: "control", CheckStartedAt: now, Build: version, ControlBefore: gate, ControlAfter: gate,
		ControlChange: &incident.ControlChange{Operation: successionOverrideOp, SaveObservedAt: now, Caller: "terminal", OwnerPresentBefore: ctl.Ownership != nil, OwnerPresentAfter: ctl.Ownership != nil}})
}

// errSuccessionHeld cancels a pending succession at the archive step: the
// earlier loop has a SuccessionHold that no person overrode.
var errSuccessionHeld = errors.New("the earlier loop has a succession hold")

// pendingPredecessor is the earlier loop of a succession that is neither
// archived nor cancelled, with its configuration; nil when there is none.
// An earlier loop whose configuration cannot be loaded is returned with a
// nil configuration.
func pendingPredecessor(cfg *config.Config) (*control.Succession, *config.Config) {
	s, err := control.LoadSuccession(cfg.Loop.StateDir)
	if err != nil || s == nil || s.ArchivedAt != nil || s.CancelledAt != nil {
		return nil, nil
	}
	pred, err := config.Load(s.From.Config)
	if err != nil || !samePath(pred.Loop.StateDir, s.From.StateDir) {
		return s, nil
	}
	return s, pred
}

// pendingSuccessionHold is the earlier loop's SuccessionHold as it is now,
// unless a person's override recorded on the succession covers it.
// Judged by the caller under the earlier loop's locks.
func pendingSuccessionHold(s *control.Succession, pred *config.Config, now time.Time) string {
	code := control.SuccessionHoldUnavailable
	if pred != nil {
		code = control.SuccessionHold(successionGuardInput(pred, now))
	}
	if code == "" || (s.Override != nil && s.Override.Hold == code) {
		return ""
	}
	return code
}

// startSuccessionGuard re-judges, when a loop with a pending succession is
// started or enabled, the earlier loop under its tick and control locks:
// a refusal or a limit reached there since the declaration refuses the
// start. A person's override recorded for that same hold lets it start.
func startSuccessionGuard(cfg *config.Config) error {
	s, pred := pendingPredecessor(cfg)
	if s == nil {
		return nil
	}
	if pred != nil {
		release, err := lockPredecessor(pred, false)
		if err != nil {
			return err
		}
		defer release()
	}
	if code := pendingSuccessionHold(s, pred, time.Now()); code != "" {
		return &predecessorHeldError{Loop: s.From.Loop, Hold: code}
	}
	return nil
}

// refuseStartForSuccession prints the start-time refusal; ok is false when
// the command must stop.
func refuseStartForSuccession(e env, cfg *config.Config, command string, asJSON bool) (code int, ok bool) {
	err := startSuccessionGuard(cfg)
	if err == nil {
		return exitOK, true
	}
	e.errf("%s refused, nothing changed: loop %s continues loop %s, which has changed since the succession was declared: %v", command, cfg.Loop.Name, func() string {
		var h *predecessorHeldError
		if errors.As(err, &h) {
			return h.Loop
		}
		return "its earlier loop"
	}(), err)
	if asJSON {
		printPredecessorHeld(e, err)
	}
	if errors.Is(err, lock.ErrHeld) {
		return exitSkipped, false
	}
	return exitFailed, false
}

// holdForSuccession holds the new loop for a person when its succession is
// cancelled by the guard: it started with fresh limits and counters while
// the earlier loop is held for a reason only a person settles.
func holdForSuccession(e env, cfg *config.Config, from, code string) {
	note := "the loop this one continues (" + from + ") has a succession hold: " + code + "; a person resolves it there, or continues it with " + acceptPredecessorHoldFlag
	if _, err := updateControlWithHistory(cfg.Loop.StateDir, "await-user", func(f *control.File) error {
		f.AwaitingUser = true
		if f.Note == "" {
			f.Note = note
		}
		return nil
	}); err != nil {
		e.errf("warning: this loop could not be held after its succession was cancelled: %v", err)
	}
}
