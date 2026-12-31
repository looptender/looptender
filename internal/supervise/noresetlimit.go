package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const noResetLimitWords = "a usage limit with no reported reset"

func (t *tick) loadModelLimit(obs decide.Observation) state.ModelLimit {
	l, err := state.LoadModelLimit(t.loop.StateDir)
	if err != nil {
		t.warn("the count of usage limits with no reported reset could not be read: %v; it starts again", err)
		return state.ModelLimit{}
	}
	before := l
	model := state.ModelFamily(obs.TurnModel)
	worked := obs.State == decide.Idle && !obs.IdleUsageLimit && model != ""
	if l.Strike != nil && (obs.State == decide.Error && !obs.NoResetLimit || worked && model == l.Strike.Model) {
		l.Strike = nil
	}
	if l.Ladder != nil && worked && model == l.Ladder.Model && !l.Ladder.BackAt.IsZero() {
		l.Ladder = nil
	}
	if l != before {
		t.saveModelLimit(l)
	}
	return l
}

func (t *tick) noResetStep(a adapter.Adapter, ms adapter.ModelSetter, obs decide.Observation, setting *state.ModelStepSetting, rec *state.ModelStep, limit state.ModelLimit) (bool, error) {
	model := state.ModelFamily(obs.TurnModel)
	if model == "" || obs.ErrorTurn == "" {
		return false, nil
	}
	from, to, rec := nextModel(setting, rec, model)
	if to == "" {
		return false, nil
	}
	tries := 0
	l := limit.Ladder
	repeated := l != nil && l.Model == model && !l.BackAt.IsZero() && t.now.Sub(l.BackAt) <= decide.NoResetMemory
	if repeated {
		tries = l.Tries + 1
	} else if !t.limitAnswered {
		strike, wait, again := decide.CountLimit(limit.Strike, model, obs.ErrorTurn, t.now, t.loop.Errors.Backoff.Duration)
		if !again {
			limit.Strike, t.noResetWait = &strike, wait
			t.saveModelLimit(limit)
			t.stepBeforeHandoff = func() (bool, error) { return t.stepWithoutReset(a, ms, obs, from, to, rec, limit, 0) }
			return false, nil
		}
	}
	return t.stepWithoutReset(a, ms, obs, from, to, rec, limit, tries)
}

func (t *tick) stepWithoutReset(a adapter.Adapter, ms adapter.ModelSetter, obs decide.Observation, from, to string, rec *state.ModelStep, limit state.ModelLimit, tries int) (bool, error) {
	own, ok := t.queueForStep(a, obs)
	if !ok {
		return false, nil
	}
	if why := t.steppedInMeanwhile(); why != "" {
		t.warn("model step-down waits: %s; the model was not changed", why)
		return false, nil
	}
	before := limit
	step := state.ModelStep{From: from, To: to, Window: noResetLimitWords, ResetsAt: t.now.Add(decide.NoResetRetryAfter(tries)).UTC(), At: t.now, NoReset: true}
	limit.Strike = nil
	if rec != nil {
		step.From = rec.From
		if l := limit.Ladder; l != nil && l.Model == state.ModelFamily(rec.From) {
			step.ResetsAt = t.now.Add(decide.NoResetRetryAfter(l.Tries)).UTC()
		}
		if rec.ResetsAt.After(t.now) {
			step.ResetsAt, step.NoReset = rec.ResetsAt, rec.NoReset
		}
	} else {
		limit.Ladder = &state.ModelLadder{Model: state.ModelFamily(from), Tries: tries}
	}
	if !t.saveModelLimit(limit) {
		return false, nil
	}
	return t.applyModelStep(a, ms, obs, step, noResetLimitWords, own, func(why string) bool {
		undone := t.undoModelStep(ms, from, rec, why)
		if undone {
			t.saveModelLimit(before)
		}
		return undone
	})
}

func (t *tick) saveModelLimit(l state.ModelLimit) bool {
	if err := state.SaveModelLimit(t.loop.StateDir, l); err != nil {
		t.warn("the count of usage limits with no reported reset could not be saved: %v", err)
		return false
	}
	return true
}
