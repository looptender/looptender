package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

const (
	opCompletionRequested = "complete_requested"
	opCompletionRefused   = "complete_request_refused"
	codexSessionVar       = "CODEX_THREAD_ID"
)

type completionRefusal string

func (r completionRefusal) Error() string { return string(r) }

const (
	completionStopped  = completionRefusal("the loop is stopped")
	completionPaused   = completionRefusal("the loop is paused")
	completionHeld     = completionRefusal("the loop is waiting for a person")
	completionDone     = completionRefusal("the loop is already complete")
	completionMoving   = completionRefusal("the loop is being transferred, or another loop took it over")
	completionOff      = completionRefusal("the loop is not enabled")
	completionAsked    = completionRefusal("the loop also has a request for a person, and that request wins")
	completionReviewed = completionRefusal("this loop completes only with a reviewed declaration, which a request cannot carry")
	completionSession  = completionRefusal("it does not come from the loop's current Codex session")
	completionControls = completionRefusal("the loop's controls changed after it was requested")
	completionGoal     = completionRefusal("the loop's goal or task changed after it was requested")
	completionGoalBad  = completionRefusal("the loop's goal or task could not be read")
)

func markCompleted(f *control.File) (declaredAt time.Time) {
	if !f.Completed {
		declaredAt = f.Completion.DeclaredAt
	}
	f.Completed = true
	if f.AwaitingUser {
		f.OpenQuestion = &control.OpenQuestion{Note: f.Note, At: time.Now().UTC()}
	}
	f.AwaitingUser = false
	return declaredAt
}

func bindCompletion(cfg *config.Config, f *control.File, review *completionSnapshot) error {
	completion, err := control.RecordCompletion(cfg.Loop.StateDir, cfg.Loop.Name, time.Now().UTC())
	if err != nil {
		return err
	}
	if review != nil {
		completion.Assignments = review.declaration.Assignments
		completion.AssignmentRevision = review.declaration.AssignmentRevision
	}
	f.Completion = completion
	return nil
}

func reportCompletion(e env, cfg *config.Config, declaredAt time.Time, via, thread string) {
	if declaredAt.IsZero() || cfg.Loop.Report == nil || !cfg.Loop.Report.ReportsEvent("complete") {
		return
	}
	event := report.Event{Type: "complete", Loop: cfg.Loop.Name, At: declaredAt,
		Text: cfg.Loop.Name + ": completion declared; keepgoing has not independently verified success.",
		Data: map[string]any{"basis": "explicit_declaration", "verification": "not_recorded"}}
	if via != "" {
		event.Text += " It was " + requestCallerText(thread) + "."
		for k, v := range requestCallerFacts(via, thread) {
			event.Data[k] = v
		}
	}
	if err := reporter(e, cfg).Report(e.ctx, event); err != nil {
		e.errf("warning: completion hold saved; report delivery unconfirmed (no automatic retry): %v", err)
	}
}

func completionRecorded(stateDir string) bool {
	f, err := control.Load(stateDir)
	return err == nil && f.Completed
}

func awaitRequestPresent(cfg *config.Config) bool {
	req, bad := nativelane.PendingAwait(cfg.Loop.StateDir, cfg.Loop.Name)
	return req != nil || bad != ""
}

func admitCompletionRequest(cfg *config.Config, f control.File) error {
	switch {
	case f.Stop:
		return completionStopped
	case f.Paused:
		return completionPaused
	case f.AwaitingUser, f.Question != nil, f.EpisodeHold, len(f.BriefHold) > 0:
		return completionHeld
	case f.Completed:
		return completionDone
	case f.PendingTransfer != nil, f.SupersededBy != "":
		return completionMoving
	case !f.Supervising():
		return completionOff
	case cfg.Loop.AssignmentCompletion:
		return completionReviewed
	case awaitRequestPresent(cfg):
		return completionAsked
	}
	return nil
}

func completionRequestBinding(cfg *config.Config, f control.File) (nativelane.CompletionBinding, error) {
	dir := cfg.Loop.StateDir
	b := nativelane.CompletionBinding{ControlAt: f.UpdatedAt}
	st, err := state.Load(dir)
	if err != nil || activeAgent(cfg).Adapter != "codex" {
		return b, completionSession
	}
	b.Session, err = runner.Dir(filepath.Join(dir, "targets", st.Target())).LatestCodexSession()
	if err != nil || b.Session == "" {
		return b, completionSession
	}
	return bindCompletionWork(cfg, b)
}

func threadCompletionBinding(cfg *config.Config, f control.File) (nativelane.CompletionBinding, error) {
	b := nativelane.CompletionBinding{ControlAt: f.UpdatedAt}
	var err error
	if b.Thread, err = threadRequestBinding(cfg, f); err != nil {
		return b, err
	}
	return bindCompletionWork(cfg, b)
}

func bindCompletionWork(cfg *config.Config, b nativelane.CompletionBinding) (nativelane.CompletionBinding, error) {
	dir := cfg.Loop.StateDir
	goal, err := control.LoadGoal(dir)
	if err != nil {
		return b, completionGoalBad
	}
	if goal != nil {
		b.GoalID, b.GoalRevision = goal.ID, goal.Summary().Revision
	}
	text, err := cfg.Loop.PromptText()
	if err != nil {
		return b, completionGoalBad
	}
	sum := sha256.Sum256([]byte(text + "\x00" + prompt.WorkingAgreementObserver(dir).Revision()))
	b.Task = hex.EncodeToString(sum[:])
	return b, nil
}

func checkCompletionBinding(want, now nativelane.CompletionBinding) error {
	if err := checkThreadBinding(want.Thread, now.Thread); err != nil {
		return err
	}
	switch {
	case !want.ControlAt.Equal(now.ControlAt):
		return completionControls
	case want.Session != now.Session:
		return completionSession
	case want.Task != now.Task, want.GoalID != now.GoalID, want.GoalRevision != now.GoalRevision:
		return completionGoal
	}
	return nil
}

func requestCompletion(e env, cfg *config.Config, note string) (code int, handled bool) {
	dir := cfg.Loop.StateDir
	if !ownSession(cfg) || os.Getenv(nativelane.EnvLaneID) != "" || activeAgent(cfg).Codex == nil {
		return 0, false
	}
	ctl, err := control.Load(dir)
	if err != nil {
		return 0, false
	}
	refused := func(why error) (int, bool) {
		e.errf("complete refused, nothing requested: %v", why)
		return exitFailed, true
	}
	if err := admitCompletionRequest(cfg, ctl); err != nil {
		return refused(err)
	}
	b, err := completionRequestBinding(cfg, ctl)
	if err != nil {
		return refused(err)
	}
	if os.Getenv(codexSessionVar) != b.Session {
		return refused(completionSession)
	}
	r, err := nativelane.RequestCompletion(dir, cfg.Loop.Name, note, b, time.Now())
	switch {
	case errors.Is(err, nativelane.ErrCompletionPending):
		e.errf("complete: an earlier completion request is still pending, so nothing new was requested. The loop is not marked complete yet. Check looptender status for this loop.")
		return exitFailed, true
	case errors.Is(err, nativelane.ErrAwaitNote):
		return refused(err)
	case err != nil:
		return 0, false
	}
	fmt.Fprintf(e.stdout, "%s: completion requested, not recorded yet. The loop's supervisor records it at its next check, unless a hold, a control change or a changed goal comes first. Until then the loop is not complete. Check looptender status for this loop before relying on it. The request expires at %s.\n",
		cfg.Loop.Name, r.ExpiresAt().Format(time.RFC3339))
	return exitOK, true
}

func settleFixedRequests(e env, cfg *config.Config, now time.Time) {
	asked := awaitRequestPresent(cfg)
	settleAwaitRequest(e, cfg, now)
	settleCompletionRequest(e, cfg, now, asked)
}

func refuseCompletionRequest(e env, cfg *config.Config, why string, facts map[string]any) {
	if err := nativelane.RemoveCompletion(cfg.Loop.StateDir); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			e.errf("warning: a completion request was refused (%s) but could not be removed; the loop is not marked complete from it", why)
		}
		return
	}
	noteCompletionRefused(e, cfg, why, facts)
}

func noteCompletionRefused(e env, cfg *config.Config, why string, facts map[string]any) {
	e.errf("warning: a completion request was refused, and the loop is not marked complete from it: %s", why)
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: opCompletionRefused, Reason: why, Extra: facts})
}

func settleCompletionRequest(e env, cfg *config.Config, now time.Time, asked bool) {
	dir := cfg.Loop.StateDir
	req, bad := nativelane.PendingCompletion(dir, cfg.Loop.Name)
	if bad != "" {
		refuseCompletionRequest(e, cfg, bad, nil)
		return
	}
	if req == nil {
		return
	}
	thread := req.Binding.Thread.Thread
	facts := requestCallerFacts(req.Via, thread)
	bind := completionRequestBinding
	if req.Version == nativelane.ThreadRequestVersion {
		bind = threadCompletionBinding
	}
	if expired, why := req.Expired(now); expired {
		refuseCompletionRequest(e, cfg, why, facts)
		return
	}
	if asked {
		refuseCompletionRequest(e, cfg, completionAsked.Error(), facts)
		return
	}
	taken := false
	var declaredAt time.Time
	f, err := updateControlFromAnnotated(dir, opCompletionRequested, requestOriginOf(req.Via), func(f *control.File) error {
		if err := admitCompletionRequest(cfg, *f); err != nil {
			return err
		}
		current, err := bind(cfg, *f)
		if err != nil {
			return err
		}
		if err := checkCompletionBinding(req.Binding, current); err != nil {
			return err
		}
		if err := bindCompletion(cfg, f, nil); err != nil {
			return completionGoalBad
		}
		if err := nativelane.RemoveCompletion(dir); err != nil {
			return errors.New("the request file could not be removed")
		}
		taken = true
		declaredAt = markCompleted(f)
		if req.Note != "" {
			f.Note = req.Note
		}
		return nil
	}, func(_ control.File, c *incident.ControlChange) { c.Caller = "unavailable" })
	var refusal completionRefusal
	switch {
	case err == nil:
	case errors.Is(err, errControlHistory):
		e.errf("warning: %v", err)
	case errors.Is(err, lock.ErrHeld):
		return
	case errors.As(err, &refusal):
		refuseCompletionRequest(e, cfg, refusal.Error(), facts)
		return
	case taken:
		noteCompletionRefused(e, cfg, "the completion could not be saved", facts)
		return
	default:
		e.errf("warning: a completion request was not applied, and the loop is not marked complete from it: %v", err)
		return
	}
	if err := state.Append(dir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: opCompletionRequested, Reason: f.Summary(), Extra: facts}); err != nil {
		e.errf("warning: %v", err)
	}
	reportCompletion(e, cfg, declaredAt, req.Via, thread)
}

func completionRequestOf(cfg *config.Config, f control.File) *awaitRequestView {
	dir := cfg.Loop.StateDir
	if f.Completed {
		if at, op := requestedAt(dir, completionRequestedOperation, "", func(c *incident.Controls) bool { return c.Completed }); at != nil {
			v := &awaitRequestView{State: "applied", SetAt: at,
				Text: "this completion came from a request file in the loop's request folder; the supervisor recorded it at " + at.UTC().Format(time.RFC3339)}
			if op != opCompletionRequested {
				v.nameCaller(nativelane.ViaBBPlugin, requestedByThread(dir, opCompletionRequested, *at))
			}
			return v
		}
	}
	req, bad := nativelane.PendingCompletion(dir, cfg.Loop.Name)
	if bad != "" {
		return &awaitRequestView{State: "unreadable", Text: "a completion request cannot be used, and the loop was not marked complete from it: " + bad + "; it is refused at the next check"}
	}
	if req == nil {
		return nil
	}
	expires := req.ExpiresAt()
	v := &awaitRequestView{State: "pending", RequestedAt: &req.RequestedAt, ExpiresAt: &expires,
		Text: "completion was requested at " + req.RequestedAt.UTC().Format(time.RFC3339) + " and is not recorded yet; the supervisor decides at its next check, and a hold, a control change or a changed goal refuses it; it expires at " + expires.UTC().Format(time.RFC3339)}
	v.nameCaller(req.Via, req.Binding.Thread.Thread)
	return v
}
