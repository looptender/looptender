package supervise

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const modelStepTimeout = 20 * time.Second

func (t *tick) modelStep(a adapter.Adapter, target string, obs decide.Observation, inWindow bool) (bool, error) {
	if t.opts.DryRun || target != state.Primary {
		return false, nil
	}
	if c := t.ctl; !c.Enabled || c.SupersededBy != "" || c.Paused || c.Stop || c.AwaitingUser || c.Completed {
		return false, nil
	}
	if t.admission.Defer {
		return false, nil
	}
	dir := t.loop.StateDir
	setting, err := state.LoadModelStepSetting(dir)
	if err != nil {
		t.warn("the model step-down setting could not be read: %v", err)
		return false, nil
	}
	rec, err := state.LoadModelStep(dir)
	if err != nil {
		t.warn("the model step-down record could not be read: %v", err)
		return false, nil
	}
	ms, canSet := a.(adapter.ModelSetter)
	limit := t.loadModelLimit(obs)
	if rec != nil && rec.SetBack != nil && (!canSet || !t.settleSetBack(ms, rec, obs)) {
		return false, nil
	}
	if rec != nil && !t.now.Before(rec.ResetsAt) {
		if rec.Failed {
			t.clearModelStep()
			rec = nil
		} else if obs.State == decide.Idle && canSet {
			return false, t.stepBack(ms, *rec, obs, setting, limit)
		}
	}
	if rec != nil && rec.Unsent && inWindow {
		if done, err := t.sendAfterFailedSetBack(a, rec, obs); done {
			return true, err
		}
	}
	if setting == nil || !canSet || !inWindow {
		return false, nil
	}
	if obs.NoResetLimit && !obs.Retrying {
		return t.noResetStep(a, ms, obs, setting, rec, limit)
	}
	w := obs.LimitWindow
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrRateLimit || !obs.ResetsAt.After(t.now) || w.AllModels() || t.answerForAllModels {
		return false, nil
	}
	blocked := w.Model()
	if blocked == "" {
		blocked = state.ModelFamily(obs.LimitModel)
		if blocked == "" {
			t.warn("model step-down: the usage limit names no model and BB reported none for the turn that reached it, so the model was not changed")
			return false, nil
		}
		if state.ModelFamily(obs.TurnModel) != blocked {
			return false, nil
		}
	}
	from, to, rec := nextModel(setting, rec, blocked)
	if to == "" {
		return false, nil
	}
	step := state.ModelStep{From: from, To: to, Window: cmp.Or(w.Key, w.Words()), ResetsAt: obs.ResetsAt.UTC(), At: t.now}
	if rec != nil {
		step.From, step.ResetsAt, step.NoReset, step.Effort = rec.From, rec.ResetsAt, rec.NoReset, rec.Effort
	}
	own, ok := t.queueForStep(a, obs)
	if !ok {
		return false, nil
	}
	return t.applyModelStep(a, ms, obs, step, from, w.Words(), own, rec)
}

func nextModel(setting *state.ModelStepSetting, rec *state.ModelStep, blocked string) (from, to string, inForce *state.ModelStep) {
	i := slices.IndexFunc(setting.Models, func(m string) bool { return state.ModelFamily(m) == blocked })
	if rec != nil && rec.StoodDown {
		rec = nil
	}
	if i < 0 || i+1 >= len(setting.Models) || rec != nil && (rec.Failed || rec.NextFailed || setting.Models[i] != rec.To) {
		return "", "", rec
	}
	return setting.Models[i], setting.Models[i+1], rec
}

func (t *tick) applyModelStep(a adapter.Adapter, ms adapter.ModelSetter, obs decide.Observation, step state.ModelStep, from, limit string, own *adapter.OwnRetry, before *state.ModelStep) (bool, error) {
	dir := t.loop.StateDir
	if why := t.steppedInMeanwhile(); why != "" {
		t.warn("model step-down waits: %s; the model was not changed", why)
		return false, nil
	}
	was, err := t.optionsNow(ms)
	if err != nil {
		t.warn("model step-down waits: %v; the model was not changed", err)
		return false, nil
	}
	from, effort := cmp.Or(was.Model, from), was.Reasoning
	if before == nil || step.Effort == "" {
		step.Effort = effort
	}
	if err := state.SaveModelStep(dir, &step); err != nil {
		t.warn("the model step-down could not be recorded, so the model was not changed: %v", err)
		return false, nil
	}
	step.EffortAfter, err = t.changeModel(ms, from, step.To, effort, effort)
	if err != nil {
		failed := step
		if before != nil {
			failed = *before
			failed.NextFailed = true
		}
		if t.keepSetBack(&failed, err, "the change to "+step.To+" failed") {
			failed.SetBack.FailedStep = before == nil
		} else if before == nil {
			failed.Failed, failed.Failure = true, stepFailure
		}
		if serr := state.SaveModelStep(dir, &failed); serr != nil {
			t.warn("the failed model step-down could not be recorded: %v", serr)
		}
		t.warn("model step-down to %s failed: %v; not tried again until %s", step.To, err, step.ResetsAt.Format(time.RFC3339))
		t.res.ModelStep = "step_failed"
		return false, nil
	}
	if err := state.SaveModelStep(dir, &step); err != nil {
		t.warn("the effort after the model step-down could not be recorded, so it stays as it is when the model moves back: %v", err)
	}
	why := t.steppedInMeanwhile()
	if why != "" {
		undone, err := t.undoModelStep(ms, from, step.To, effort, before, why)
		if undone {
			return false, nil
		}
		t.keepSetBack(&step, err, "")
	}
	t.res.ModelStep = "stepped_down"
	if step.NoReset {
		t.st.Reprompts = 0
	}
	at := step.ResetsAt.Format(time.RFC3339)
	back, until := fmt.Sprintf("It moves back to %s after that limit resets at %s.", step.From, at), "until it resets"
	if step.NoReset {
		back, until = fmt.Sprintf("No reset was reported, so looptender tries %s again after %s.", step.From, at), "no reset reported; "+step.From+" is tried again after "+at
	}
	t.saveModelStepNote(fmt.Sprintf("[keepgoing:model-step to=%s from=%s resets=%s]\nlooptender notice: this conversation now runs on %s instead of %s, on the same account, because %s reached a usage limit (%s). %s",
		step.To, step.From, resetField(step), step.To, step.From, step.From, limit, back))
	if why != "" {
		step.Unsent, step.SetBackError = true, why
		if err := state.SaveModelStep(dir, &step); err != nil {
			t.warn("the model step-down could not be recorded as not sent: %v", err)
		}
		return false, nil
	}
	t.cancelOwnRetry(a, own)
	d := decide.Decision{Action: decide.Reprompt, Reason: fmt.Sprintf("%s reached; stepped down to %s on the same account, %s", limit, step.To, until)}
	t.res.Action, t.res.Reason = string(d.Action), d.Reason
	t.decisionInput = decide.Input{Obs: obs}
	return true, t.act(a, d)
}

func (t *tick) sendAfterFailedSetBack(a adapter.Adapter, rec *state.ModelStep, obs decide.Observation) (bool, error) {
	model := state.ModelFamily(obs.TurnModel)
	atLimit := obs.State == decide.Error && obs.ErrorClass == decide.ErrRateLimit && (model == "" || model != state.ModelFamily(rec.To))
	if obs.State == decide.Unknown || obs.State == decide.Stopping || obs.State == decide.Pending || rec.StoodDown || atLimit && !t.now.Before(rec.ResetsAt) {
		return false, nil
	}
	var own *adapter.OwnRetry
	if atLimit {
		var ok bool
		if own, ok = t.queueForStep(a, obs); !ok {
			return false, nil
		}
		if why := t.steppedInMeanwhile(); why != "" {
			t.warn("model step-down waits: %s; nothing was sent", why)
			return false, nil
		}
	}
	rec.Unsent = false
	if err := state.SaveModelStep(t.loop.StateDir, rec); err != nil {
		t.warn("the model step-down record could not be saved, so nothing was sent on %s: %v", rec.To, err)
		return false, nil
	}
	if !atLimit {
		return false, nil
	}
	t.cancelOwnRetry(a, own)
	d := decide.Decision{Action: decide.Reprompt, Reason: fmt.Sprintf("this conversation already runs on %s, and nothing was sent on it yet", rec.To)}
	t.res.Action, t.res.Reason = string(d.Action), d.Reason
	t.decisionInput = decide.Input{Obs: obs}
	return true, t.act(a, d)
}

func resetField(s state.ModelStep) string {
	if s.NoReset {
		return "unknown"
	}
	return s.ResetsAt.Format(time.RFC3339)
}

func (t *tick) steppedInMeanwhile() string {
	if t.heldNow() {
		return "the loop was paused, stopped or held while this check ran"
	}
	if pc := PersonClaimOf(t.loop.StateDir, t.now); pc != decide.PersonClaimNone {
		return personClaimError{claim: pc}.reason()
	}
	return ""
}

func (t *tick) undoModelStep(ms adapter.ModelSetter, model, now, effort string, before *state.ModelStep, why string) (bool, error) {
	current, err := t.optionsNow(ms)
	if err == nil {
		_, err = t.changeModel(ms, cmp.Or(current.Model, now), model, current.Reasoning, effort)
	}
	if err != nil {
		t.warn("model step-down: %s; the model could not be set back to %s: %v; nothing was cancelled or sent", why, model, err)
		return false, err
	}
	t.warn("model step-down waits: %s; the model was set back to %s, and nothing was cancelled or sent", why, model)
	if err := state.SaveModelStep(t.loop.StateDir, before); err != nil {
		t.warn("the model step-down record could not be cleared: %v", err)
	}
	return true, nil
}

func (t *tick) queueForStep(a adapter.Adapter, obs decide.Observation) (own *adapter.OwnRetry, ok bool) {
	c, can := a.(adapter.ProviderRetryCanceller)
	if !can || obs.Queued == 0 {
		return nil, true
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	defer cancel()
	r, err := c.OwnRetry(ctx)
	switch {
	case err != nil:
		t.warn("model step-down waits: what is queued on the conversation could not be read: %v", err)
		return nil, false
	case r.Owner == decide.RetryAbsent:
		return nil, true
	case r.Only():
		return &r, true
	case r.Owner.NeverDelivered():
		t.warn("model step-down waits: a message that was never delivered is queued on the conversation, and is kept")
	default:
		t.warn("model step-down waits: a retry is queued on the conversation that is not certainly BB's own and the only thing queued, so it is kept")
	}
	return nil, false
}

func (t *tick) cancelOwnRetry(a adapter.Adapter, own *adapter.OwnRetry) {
	c, ok := a.(adapter.ProviderRetryCanceller)
	if !ok || own == nil {
		return
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	defer cancel()
	if cancelled, err := c.CancelOwnRetry(ctx, *own); err != nil {
		t.warn("model step-down: BB's own pending retry on the earlier model could not be cancelled: %v", err)
	} else if !cancelled {
		t.warn("model step-down: BB's own pending retry was no longer the only thing queued, so nothing was cancelled")
	}
}

func (t *tick) stepBack(ms adapter.ModelSetter, rec state.ModelStep, obs decide.Observation, setting *state.ModelStepSetting, limit state.ModelLimit) error {
	now := state.ModelFamily(obs.TurnModel)
	if rec.StoodDown {
		if now != "" && now == state.ModelFamily(rec.From) {
			t.clearModelStep()
		}
		return nil
	}
	switch {
	case setting != nil && obs.TurnModel == "" && t.now.Sub(rec.ResetsAt) >= state.UnconfirmedFor:
		rec.StoodDown, rec.StoodDownAt, rec.StoodDownWhy = true, t.now, "looptender could not confirm the conversation's model"
		if err := state.SaveModelStep(t.loop.StateDir, &rec); err != nil {
			t.warn("the model step-down record could not be saved: %v", err)
		}
		t.res.ModelStep = "stood_down"
		t.warn("model step-down: not moved back to %s: BB reported no model for the conversation for a day after the reset, so it could not be confirmed; it stays on the model it is on", rec.From)
		return nil
	case setting != nil && obs.TurnModel == "":
		t.res.ModelStep = "step_back_unconfirmed"
		t.warn("model step-down: not moved back to %s yet: BB reports no model for the latest turn, so it cannot be confirmed that the conversation is still on %s", rec.From, rec.To)
		return nil
	case now != "" && now == state.ModelFamily(rec.From):
		t.clearModelStep()
		return nil
	case setting == nil || now != state.ModelFamily(rec.To):
		rec.StoodDown, rec.StoodDownAt = true, t.now
		if err := state.SaveModelStep(t.loop.StateDir, &rec); err != nil {
			t.warn("the model step-down record could not be saved: %v", err)
		}
		t.res.ModelStep = "stood_down"
		t.warn("model step-down: not moved back to %s: the conversation is no longer on %s, or step-down is off; it stays on the model it is on", rec.From, rec.To)
		return nil
	}
	was, err := t.optionsNow(ms)
	if err == nil {
		_, err = t.changeModel(ms, cmp.Or(was.Model, rec.To), rec.From, was.Reasoning, decide.EffortToRestore(rec.Effort, rec.EffortAfter, was.Reasoning))
	}
	if err != nil {
		if t.keepSetBack(&rec, err, "the change back to "+rec.From+" failed") {
			t.saveSetBack(&rec)
		}
		t.warn("stepping the model back to %s failed: %v", rec.From, err)
		return nil
	}
	t.clearModelStep()
	t.res.ModelStep = "stepped_back"
	why := "the usage limit that moved it to " + rec.To + " has reset"
	if rec.NoReset {
		why = "it is tried again after a usage limit that reported no reset"
		if l := limit.Ladder; l != nil && l.Model == state.ModelFamily(rec.From) {
			l.BackAt = t.now
			t.saveModelLimit(limit)
		}
	}
	t.saveModelStepNote(fmt.Sprintf("[keepgoing:model-step to=%s from=%s]\nlooptender notice: this conversation is back on %s: %s.", rec.From, rec.To, rec.From, why))
	return nil
}

func (t *tick) clearModelStep() {
	if err := state.SaveModelStep(t.loop.StateDir, nil); err != nil {
		t.warn("the model step-down record could not be cleared: %v", err)
	}
}

func (t *tick) saveModelStepNote(text string) {
	if err := state.SaveModelStepNote(t.loop.StateDir, &state.ModelStepNote{Text: text, At: t.now}); err != nil {
		t.warn("the model change could not be kept for the agent's next message: %v", err)
	}
}

func (t *tick) withModelStepNote(text string) (string, bool) {
	n, err := state.LoadModelStepNote(t.loop.StateDir)
	if err != nil || n == nil || t.opts.DryRun {
		return text, false
	}
	return text + "\n\n" + n.Text + "\n", true
}

func (t *tick) modelStepNoteSent(carried bool, err error) {
	if carried && err == nil {
		if serr := state.SaveModelStepNote(t.loop.StateDir, nil); serr != nil {
			t.warn("the model change line could not be cleared: %v", serr)
		}
	}
}
