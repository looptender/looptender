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

const acceptPredecessorHoldFlag = "--accept-predecessor-hold"

var errPredecessorHeld = errors.New("the earlier loop cannot be continued by a new loop without a person")

type predecessorHeldError struct {
	Loop, Hold string
}

func (p *predecessorHeldError) Error() string {
	return fmt.Sprintf("%v: loop %s: %s; %s. A new loop starts with fresh limits and counters and none of the earlier loop's holds, so that would start the work again past this hold. Only a person may continue it anyway: from an ordinary terminal outside BB, with %s", errPredecessorHeld, p.Loop, control.SuccessionHoldText(p.Hold), control.SuccessionHoldRemedy(p.Hold), acceptPredecessorHoldFlag)
}

func (p *predecessorHeldError) Unwrap() error { return errPredecessorHeld }

var errOverrideNotPerson = errors.New(acceptPredecessorHoldFlag + " is a person's: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker")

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
		in.NoProgressReached = p != nil && p.Reached(p.ObservedAt, timeout)
	}
	return in
}

func overrideByPerson() error {
	if os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != "" || menuOriginMarked() {
		return errOverrideNotPerson
	}
	return nil
}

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

const successionFreshText = "A loop that continues another starts with its own limits and counters: its send count, no-progress clock, re-prompt and nudge counts and refusal record start at zero, and its deadline is its own configuration's. The earlier loop's holds, open question and records stay on the earlier loop and are not carried; a deadline or send limit reached there is not inherited."

const refusalPredecessorHeld = "predecessor_held"

func printPredecessorHeld(e env, err error) {
	var held *predecessorHeldError
	if errors.As(err, &held) {
		_ = json.NewEncoder(e.stdout).Encode(refusedResult{SchemaVersion: 1, Outcome: "refused", Refusal: sessionRefusal{Code: refusalPredecessorHeld, OtherLoop: held.Loop, SuccessionHold: held.Hold}})
	}
}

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

type declaredSuccessorError struct {
	predecessorHeldError
	Thread string
}

func (d *declaredSuccessorError) Error() string {
	return fmt.Sprintf("%v: BB thread %s is declared as where loop %s's work continues, and %s; %s. A fresh loop here would continue that work with fresh limits and counters and none of its holds. Continue it with --succeeds, which only a person may override, or a person clears the declaration with looptender successor --clear on loop %s", errPredecessorHeld, d.Thread, d.Loop, control.SuccessionHoldText(d.Hold), control.SuccessionHoldRemedy(d.Hold), d.Loop)
}

func (d *declaredSuccessorError) Unwrap() error { return &d.predecessorHeldError }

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

type successionOpts struct {
	accept, tickHeld, locked bool
	via                      string
}

const successionOverrideOp = "succession_override"

func recordSuccessionOverride(succ *config.Config, from string, o control.SuccessionOverride) {
	_ = state.Append(succ.Loop.StateDir, state.Event{Loop: succ.Loop.Name, Event: "control", Action: successionOverrideOp, Reason: o.Hold, Extra: map[string]any{"from": from, "by": o.By}})
	ctl, _ := control.Load(succ.Loop.StateDir)
	gate := incident.Gate(ctl.Gate())
	now := time.Now().UTC()
	_ = incident.Append(succ.Loop.StateDir, incident.Record{Kind: "control", CheckStartedAt: now, Build: version, ControlBefore: gate, ControlAfter: gate,
		ControlChange: &incident.ControlChange{Operation: successionOverrideOp, SaveObservedAt: now, Caller: "terminal", OwnerPresentBefore: ctl.Ownership != nil, OwnerPresentAfter: ctl.Ownership != nil}})
}

var errSuccessionHeld = errors.New("the earlier loop has a succession hold")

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

func holdForSuccession(e env, cfg *config.Config, from, code string) {
	note := "the loop this one continued (" + from + ") has a succession hold: " + code + "; the succession was cancelled. A person resolves the hold there, or records a new succession with archive -c ITS_CONFIG --succeeded-by THIS_CONFIG " + acceptPredecessorHoldFlag + " from an ordinary terminal outside BB"
	if _, err := updateControlWithHistory(cfg.Loop.StateDir, "await-user", func(f *control.File) error {
		f.AwaitingUser, f.AwaitingOrigin = true, nil
		if f.Note == "" {
			f.Note = note
		}
		return nil
	}); err != nil {
		e.errf("warning: this loop could not be held after its succession was cancelled: %v", err)
	}
}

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

func cancelSuccession(e env, cfg *config.Config, s *control.Succession, why string, now time.Time) {
	at := now.UTC()
	s.CancelledAt, s.Cancelled, s.Waiting = &at, why+"; nothing was archived, and a new declaration is needed to archive it", ""
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: "succession_cancelled", Reason: s.From.Loop})
	if err := control.SaveSuccession(cfg.Loop.StateDir, *s); err != nil {
		e.errf("warning: the succession record could not be updated: %v", err)
	}
}

func cancelForHold(e env, cfg *config.Config, s *control.Succession, code string, now time.Time) {
	cancelSuccession(e, cfg, s, fmt.Sprintf("the earlier loop %s: %s, and no person overrode that hold (%s)", s.From.Loop, control.SuccessionHoldText(code), code), now)
	holdForSuccession(e, cfg, s.From.Loop, code)
}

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
	out, _ := json.Marshal(supervise.Result{At: now.UTC(), Loop: cfg.Loop.Name, State: "not observed", Window: "not checked", Action: action,
		Reason: "the loop this one continues (" + s.From.Loop + ") has a succession hold (" + hold + "); the succession is cancelled and this loop is held for a person"})
	fmt.Fprintln(e.stdout, string(out))
	return exitOK, true
}
