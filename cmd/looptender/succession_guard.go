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
	"github.com/looptender/looptender/internal/supervise"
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
	in.PendingTransfer, in.Stop, in.Paused, in.Completed, in.AwaitingUser = ctl.PendingTransfer != nil, ctl.Stop, ctl.Paused, ctl.Completed, ctl.AwaitingUser
	if ctl.AwaitingUser {
		in.Waiting = waitOf(pred.Loop.StateDir, ctl) != nil
		own, unconfirmed, err := ownQuestionOf(pred.Loop.StateDir, ctl)
		if err != nil {
			in.Unreadable = true
			return in
		}
		in.OwnQuestion, in.OwnQuestionUnconfirmed = own, unconfirmed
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
	// via is a --succeeds-via value ("" for none): the declaration was
	// asked through the BB plugin (via.go).
	via string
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
	note := "the loop this one continued (" + from + ") has a succession hold: " + code + "; the succession was cancelled. A person resolves the hold there, or records a new succession with archive -c ITS_CONFIG --succeeded-by THIS_CONFIG " + acceptPredecessorHoldFlag + " from an ordinary terminal outside BB"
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

// ownQuestionOf says whether the loop's await-user is its owner thread's own
// question, which that thread could withdraw now, by the same tests as
// await-user --withdraw: own-question.json not withdrawn, the control record
// unchanged since and the owner the same, and the history's last control
// change that await-user, saved by the owner thread. own also needs the
// record from before it to have held nothing, so withdrawing it would leave
// no other hold. unconfirmed: the record and the control record agree, but
// the history does not show it (trimmed or unreadable), so its origin
// cannot be established. err: the record exists and cannot be read.
func ownQuestionOf(stateDir string, ctl control.File) (own, unconfirmed bool, err error) {
	h, err := control.LoadSelfHold(stateDir, control.OwnQuestionFileName)
	if err != nil {
		return false, false, err
	}
	if h == nil || h.WithdrawnAt != nil || h.Caller != "owner_thread" || !h.Unchanged(ctl) {
		return false, false, nil
	}
	if t, g := ownerOf(ctl); t == "" || t != h.Thread || g != h.Generation {
		return false, false, nil
	}
	last := lastControlChange(stateDir)
	if last == nil || last.ControlChange.Operation != "await-user" || last.ControlChange.Caller != "owner_thread" || last.ControlAfter == nil || !last.ControlAfter.AwaitingUser {
		return false, true, nil
	}
	b := h.Before
	return !b.Paused && !b.Stop && !b.AwaitingUser && !b.Completed && b.PendingTransfer == nil, false, nil
}

// cancelSuccession ends a pending succession without archiving, with why.
func cancelSuccession(e env, cfg *config.Config, s *control.Succession, why string, now time.Time) {
	at := now.UTC()
	s.CancelledAt, s.Cancelled, s.Waiting = &at, why+"; nothing was archived, and a new declaration is needed to archive it", ""
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: "succession_cancelled", Reason: s.From.Loop})
	if err := control.SaveSuccession(cfg.Loop.StateDir, *s); err != nil {
		e.errf("warning: the succession record could not be updated: %v", err)
	}
}

// cancelForHold cancels a pending succession for the earlier loop's
// succession hold and holds this loop for a person.
func cancelForHold(e env, cfg *config.Config, s *control.Succession, code string, now time.Time) {
	cancelSuccession(e, cfg, s, fmt.Sprintf("the earlier loop %s: %s, and no person overrode that hold (%s)", s.From.Loop, control.SuccessionHoldText(code), code), now)
	holdForSuccession(e, cfg, s.From.Loop, code)
}

// guardSuccessionBeforeTick judges, before a check of a loop whose
// succession is pending can send anything, the earlier loop under its tick
// and control locks. A succession hold no person overrode cancels the
// succession and holds this loop, and the check does not run. A loop that
// is held already, or has a stop to carry out, is left to its check: it
// sends nothing, and a stop wins. stop reports that the check must not run.
func guardSuccessionBeforeTick(e env, cfg *config.Config, dryRun bool, now time.Time) (code int, stop bool) {
	s, pred := pendingPredecessor(cfg)
	if s == nil {
		return exitOK, false
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil || !ctl.Supervising() || ctl.Stop {
		return exitOK, false
	}
	if pred != nil {
		release, err := lockPredecessor(pred, false)
		if err != nil {
			recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "succession_predecessor_busy", "", dryRun, "failed")
			e.errf("loop %s continues loop %s, whose locks are held; nothing checked or sent, the next check tries again", cfg.Loop.Name, s.From.Loop)
			return exitSkipped, true
		}
		defer release()
	}
	// A record whose authority no longer holds (no matching mark, an owner
	// that changed) is cancelled by the archive step as before; the guard
	// judges only a succession the earlier loop agreed to.
	pf, err := control.Load(s.From.StateDir)
	if err == nil {
		if aerr := successionAuthority(cfg, s, pf); errors.Is(aerr, errSuccessionUnmarked) || errors.Is(aerr, errSuccessionOwner) || errors.Is(aerr, errSuccessionAuthority) {
			return exitOK, false
		}
	}
	hold := pendingSuccessionHold(s, pred, now)
	if hold == "" {
		return exitOK, false
	}
	recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "succession_hold", "", dryRun, "failed")
	e.errf("loop %s continues loop %s, which %s; no person overrode that hold, so nothing was checked or sent", cfg.Loop.Name, s.From.Loop, control.SuccessionHoldText(hold))
	action := "await_user"
	if dryRun {
		action = "none"
	} else {
		cancelForHold(e, cfg, s, hold, now)
	}
	// One result, as every completed check prints, so a scheduler or a
	// person reading it sees why nothing was sent.
	out, _ := json.Marshal(supervise.Result{At: now.UTC(), Loop: cfg.Loop.Name, State: "not observed", Window: "not checked", Action: action,
		Reason: "the loop this one continues (" + s.From.Loop + ") has a succession hold (" + hold + "); the succession is cancelled and this loop is held for a person"})
	fmt.Fprintln(e.stdout, string(out))
	return exitOK, true
}
