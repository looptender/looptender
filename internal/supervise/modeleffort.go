package supervise

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	effortTries    = 3
	setBackSpacing = time.Hour
	stepFailure    = "the model could not be changed"
)

var errEffortUnread = errors.New("the conversation's effort could not be read, so it cannot be shown that the change would not raise it")

type notSetBackError struct {
	err     error
	setBack state.ModelSetBack
}

func (e *notSetBackError) Error() string { return e.err.Error() }

func (e *notSetBackError) Unwrap() error { return e.err }

func (t *tick) optionsNow(ms adapter.ModelSetter) (decide.ThreadOptions, error) {
	r, ok := ms.(adapter.ThreadOptionsReader)
	if !ok {
		return decide.ThreadOptions{}, nil
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(modelStepTimeout, t.left()))
	defer cancel()
	o := r.ThreadOptions(ctx)
	if !o.Read || !o.OptionsKnown {
		return decide.ThreadOptions{}, errEffortUnread
	}
	return o, nil
}

func readTwice(ctx context.Context, r adapter.ThreadOptionsReader) (decide.ThreadOptions, bool) {
	o := r.ThreadOptions(ctx)
	if !o.Read || !o.OptionsKnown {
		o = r.ThreadOptions(ctx)
	}
	return o, o.Read && o.OptionsKnown
}

func (t *tick) changeModel(ms adapter.ModelSetter, from, to, now, want string) (string, error) {
	deadline := time.Now().Add(min(modelStepTimeout, t.left()))
	ctx, cancel := context.WithDeadline(t.ctx, deadline)
	defer cancel()
	r, ok := ms.(adapter.ThreadOptionsReader)
	if !ok {
		return want, ms.SetModel(ctx, to, "")
	}
	var err error
	changed := false
	for i, level := range decide.EffortsDownFrom(want) {
		if i == effortTries || ctx.Err() != nil {
			break
		}
		err = ms.SetModel(ctx, to, level)
		o, read := readTwice(ctx, r)
		if !read {
			err, changed = errors.Join(err, errEffortUnread), true
			break
		}
		if err == nil {
			if o.Model == to && !decide.EffortRaised(want, o.Reasoning) {
				return o.Reasoning, nil
			}
			err = fmt.Errorf("the conversation is on %s at effort %s, not on %s at %s or lower", o.Model, o.Reasoning, to, want)
		}
		changed = changed || o.Model != from || o.Reasoning != now
	}
	if err == nil {
		err = context.DeadlineExceeded
	}
	if changed {
		if left := t.trySetBack(ms, state.ModelSetBack{Model: from, Effort: now, On: to}); left != nil {
			return "", &notSetBackError{err: err, setBack: *left}
		}
	}
	return "", err
}

func (t *tick) trySetBack(ms adapter.ModelSetter, sb state.ModelSetBack) *state.ModelSetBack {
	ctx, cancel := context.WithTimeout(t.ctx, min(modelStepTimeout, t.left()))
	defer cancel()
	err := ms.SetModel(ctx, sb.Model, sb.Effort)
	r, ok := ms.(adapter.ThreadOptionsReader)
	if !ok {
		return nil
	}
	o, read := readTwice(ctx, r)
	if read && o.Model == sb.Model && (o.Reasoning == sb.Effort || err == nil && !decide.EffortRaised(sb.Effort, o.Reasoning)) {
		return nil
	}
	if err == nil {
		err = errors.New("the change was not confirmed")
	}
	if sb.Unread = !read; read {
		sb.On, sb.OnEffort = o.Model, o.Reasoning
	}
	sb.Tries++
	sb.LastAt = t.now
	t.warn("the model could not be set back to %s: %v; %s, and the change is tried again", state.ModelAt(sb.Model, sb.Effort), err, sb.RunsOn())
	return &sb
}

func (t *tick) setBackDue(sb state.ModelSetBack) bool {
	backoff := t.loop.Errors.Backoff.Duration
	switch decide.BriefGate(decide.BriefAttempts{Failed: sb.Tries, LastAt: sb.LastAt}, t.now, max(t.loop.Errors.MaxReprompts, 1), backoff) {
	case decide.BriefAllowed:
		return true
	case decide.BriefCapped:
		return t.now.Sub(sb.LastAt) >= max(backoff, setBackSpacing)
	}
	return false
}

func (t *tick) settleSetBack(ms adapter.ModelSetter, rec *state.ModelStep, obs decide.Observation) bool {
	sb := *rec.SetBack
	if obs.State != decide.Idle && obs.State != decide.Error || !t.setBackDue(sb) {
		return false
	}
	if why := t.steppedInMeanwhile(); why != "" {
		return false
	}
	o, err := t.optionsNow(ms)
	if err != nil {
		t.warn("the model is not set back to %s yet: %v", state.ModelAt(sb.Model, sb.Effort), err)
		return false
	}
	if !sb.ChangedSince(o.Model, o.Reasoning) {
		if rec.SetBack = t.trySetBack(ms, sb); rec.SetBack != nil {
			t.saveSetBack(rec)
			return false
		}
	}
	rec.SetBack = nil
	if !rec.Unsent {
		rec.SetBackError = ""
	}
	if sb.FailedStep {
		rec.Failed, rec.Failure = true, stepFailure
	}
	t.saveSetBack(rec)
	return true
}

func (t *tick) keepSetBack(rec *state.ModelStep, err error, why string) bool {
	var left *notSetBackError
	if !errors.As(err, &left) {
		return false
	}
	rec.SetBack = &left.setBack
	if why != "" {
		rec.SetBackError = why
	}
	return true
}

func (t *tick) saveSetBack(rec *state.ModelStep) {
	if err := state.SaveModelStep(t.loop.StateDir, rec); err != nil {
		t.warn("the model step-down record could not be saved: %v", err)
	}
}
