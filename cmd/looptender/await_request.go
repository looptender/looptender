package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

const (
	opAwaitRequested = "await-user_requested"
	opAwaitRefused   = "await-user_request_refused"
)

const (
	awaitStopped = "the loop is stopped"
	awaitHeld    = "the loop is already waiting for a person; that hold and its note are unchanged"
)

type awaitRequestView struct {
	State       string     `json:"state"`
	RequestedAt *time.Time `json:"requestedAt,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	SetAt       *time.Time `json:"setAt,omitempty"`
	Text        string     `json:"text"`
}

var errAwaitWaits = errors.New("the request waits")

type awaitRefusal string

func (r awaitRefusal) Error() string { return string(r) }

func admitAwaitRequest(stateDir string, f control.File) error {
	switch {
	case f.Stop:
		return awaitRefusal(awaitStopped)
	case f.AwaitingUser && waitOf(stateDir, f) == nil:
		return awaitRefusal(awaitHeld)
	case !f.Supervising():
		return errAwaitWaits
	}
	return nil
}

func ownSession(cfg *config.Config) bool {
	if supervisedBy(cfg.Loop.StateDir) {
		return true
	}
	id := os.Getenv("BB_THREAD_ID")
	return id != "" && id == bbThreadOf(cfg)
}

func requestAwaitUser(e env, cfg *config.Config, note string) (code int, handled bool) {
	dir := cfg.Loop.StateDir
	if !ownSession(cfg) || os.Getenv(nativelane.EnvLaneID) != "" {
		return 0, false
	}
	ctl, err := control.Load(dir)
	if err != nil {
		return 0, false
	}
	if _, archived := archivedNow(dir); archived {
		e.errf("await-user refused, nothing requested: the loop is archived")
		return exitFailed, true
	}
	admitted := admitAwaitRequest(dir, ctl)
	var refusal awaitRefusal
	if errors.As(admitted, &refusal) {
		e.errf("await-user refused, nothing requested: %v", refusal)
		return exitFailed, true
	}
	r, err := nativelane.RequestAwait(dir, cfg.Loop.Name, note, time.Now())
	switch {
	case errors.Is(err, nativelane.ErrAwaitPending):
		e.errf("await-user: an earlier request is still pending, so nothing new was requested. The hold is not set yet. Check looptender status for this loop.")
		return exitFailed, true
	case errors.Is(err, nativelane.ErrAwaitNote):
		e.errf("await-user refused, nothing requested: %v", err)
		return exitFailed, true
	case err != nil:
		return 0, false
	}
	when := "The loop's supervisor sets it at its next check."
	if errors.Is(admitted, errAwaitWaits) {
		when = "The loop is " + ctl.Summary() + ", so the request waits until that ends."
	}
	fmt.Fprintf(e.stdout, "%s: hold requested, not set yet. %s Until then nothing holds the loop for this question. Check looptender status for this loop before relying on the hold. The request expires at %s.\n",
		cfg.Loop.Name, when, r.ExpiresAt().Format(time.RFC3339))
	return exitOK, true
}

func checkAwaitAssignment(cfg *config.Config, f control.File) error {
	if !cfg.Loop.AssignmentLifecycle {
		return nil
	}
	if err := control.CheckOwner(f, os.Getenv("BB_THREAD_ID"), false); err != nil {
		return err
	}
	b, err := assignmentBinding(cfg, f)
	if err != nil {
		return control.ErrAssignment
	}
	return control.CheckAssignmentAwaitUser(cfg.Loop.StateDir, b)
}

func reportAwaitUser(e env, cfg *config.Config, note string, transition bool) {
	if cfg.Loop.Report != nil && cfg.Loop.Report.Format == "bb-push" && !transition {
		return
	}
	text := cfg.Loop.Name + ": needs a person"
	if note != "" {
		text += ": " + note
	}
	if err := reporter(e, cfg).Report(e.ctx, report.Event{Type: "await_user", Loop: cfg.Loop.Name, Text: text, At: time.Now(), Data: map[string]any{"note": note}}); err != nil {
		e.errf("warning: report not delivered: %v", err)
	}
}

func refuseAwaitRequest(e env, cfg *config.Config, why string) {
	if err := nativelane.RemoveAwait(cfg.Loop.StateDir); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			e.errf("warning: a request for a person was refused (%s) but could not be removed; it is never applied", why)
		}
		return
	}
	noteAwaitRefused(e, cfg, why)
}

func noteAwaitRefused(e env, cfg *config.Config, why string) {
	e.errf("warning: a request for a person was refused, no hold set: %s", why)
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: opAwaitRefused, Reason: why})
}

func settleAwaitRequest(e env, cfg *config.Config, now time.Time) {
	dir := cfg.Loop.StateDir
	req, bad := nativelane.PendingAwait(dir, cfg.Loop.Name)
	if bad != "" {
		refuseAwaitRequest(e, cfg, bad)
		return
	}
	if req == nil {
		return
	}
	if expired, why := req.Expired(now); expired {
		refuseAwaitRequest(e, cfg, why)
		return
	}
	taken := false
	var refusal awaitRefusal
	f, err := updateControlAnnotated(dir, opAwaitRequested, func(f *control.File) error {
		if err := admitAwaitRequest(dir, *f); err != nil {
			return err
		}
		if err := checkAwaitAssignment(cfg, *f); err != nil {
			return awaitRefusal(err.Error())
		}
		if err := nativelane.RemoveAwait(dir); err != nil {
			return errors.New("the request file could not be removed")
		}
		taken = true
		f.AwaitingUser, f.AwaitingOrigin = true, nil
		if req.Note != "" {
			f.Note = req.Note
		}
		return nil
	}, func(_ control.File, c *incident.ControlChange) { c.Caller = "unavailable" })
	switch {
	case err == nil:
	case errors.Is(err, errControlHistory):
		e.errf("warning: %v", err)
	case errors.Is(err, errAwaitWaits), errors.Is(err, lock.ErrHeld):
		return
	case errors.As(err, &refusal):
		refuseAwaitRequest(e, cfg, string(refusal))
		return
	case taken:
		noteAwaitRefused(e, cfg, "the hold could not be saved")
		return
	default:
		e.errf("warning: a request for a person was not applied, no hold set: %v", err)
		return
	}
	_ = control.RemoveSelfHold(dir, control.OwnQuestionFileName)
	if err := state.Append(dir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: opAwaitRequested, Reason: f.Summary()}); err != nil {
		e.errf("warning: %v", err)
	}
	reportAwaitUser(e, cfg, f.Note, true)
}

func requestedHoldAt(stateDir string, f control.File) *time.Time {
	if !f.AwaitingUser {
		return nil
	}
	return requestedAt(stateDir, opAwaitRequested, "await-user", func(c *incident.Controls) bool { return c.AwaitingUser })
}

func requestedAt(stateDir, requested, direct string, set func(*incident.Controls) bool) *time.Time {
	j, err := incident.Load(stateDir)
	if err != nil {
		return nil
	}
	for i := len(j.Records) - 1; i >= 0; i-- {
		r := j.Records[i]
		if r.ControlAfter == nil {
			continue
		}
		if !set(r.ControlAfter) {
			return nil
		}
		if c := r.ControlChange; c != nil && c.Operation == requested {
			at := c.SaveObservedAt
			return &at
		} else if c != nil && direct != "" && c.Operation == direct {
			return nil
		}
		if r.ControlBefore != nil && !set(r.ControlBefore) {
			return nil
		}
	}
	return nil
}

func awaitRequestOf(cfg *config.Config, f control.File) *awaitRequestView {
	dir := cfg.Loop.StateDir
	if at := requestedHoldAt(dir, f); at != nil {
		return &awaitRequestView{State: "applied", SetAt: at,
			Text: "this hold came from a request file in the loop's request folder; the supervisor set it at " + at.UTC().Format(time.RFC3339)}
	}
	req, bad := nativelane.PendingAwait(dir, cfg.Loop.Name)
	if bad != "" {
		return &awaitRequestView{State: "unreadable", Text: "a request for a person cannot be used, and no hold was set from it: " + bad + "; it is refused at the next check"}
	}
	if req == nil {
		return nil
	}
	expires := req.ExpiresAt()
	return &awaitRequestView{State: "pending", RequestedAt: &req.RequestedAt, ExpiresAt: &expires,
		Text: "a hold for a person was requested at " + req.RequestedAt.UTC().Format(time.RFC3339) + " and is not set yet; the supervisor decides at its next check, and the request waits while the loop is paused, off or completed; it expires at " + expires.UTC().Format(time.RFC3339)}
}
