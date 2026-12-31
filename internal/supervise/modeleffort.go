package supervise

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

const effortTries = 3

var errEffortUnread = errors.New("the conversation's effort could not be read, so it cannot be shown that the change would not raise it")

func (t *tick) effortNow(ms adapter.ModelSetter) (string, error) {
	r, ok := ms.(adapter.ThreadOptionsReader)
	if !ok {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(modelStepTimeout, t.left()))
	defer cancel()
	o := r.ThreadOptions(ctx)
	if !o.Read || !o.OptionsKnown {
		return "", errEffortUnread
	}
	return o.Reasoning, nil
}

func (t *tick) changeModel(ms adapter.ModelSetter, from, to, now, want string) (string, error) {
	deadline := time.Now().Add(min(modelStepTimeout, t.left()))
	ctx, cancel := context.WithDeadline(t.ctx, deadline)
	defer cancel()
	r, ok := ms.(adapter.ThreadOptionsReader)
	if !ok || want == "" {
		return want, ms.SetModel(ctx, to, "")
	}
	var err error
	changed := false
	for i, level := range decide.EffortsDownFrom(want) {
		if i == effortTries || ctx.Err() != nil {
			break
		}
		err = ms.SetModel(ctx, to, level)
		o := r.ThreadOptions(ctx)
		switch {
		case !o.Read || !o.OptionsKnown:
			err, changed = errors.Join(err, errEffortUnread), true
		case err == nil && o.Model == to && !decide.EffortRaised(want, o.Reasoning):
			return o.Reasoning, nil
		case err == nil:
			err = fmt.Errorf("the conversation is on %s at effort %s, not on %s at %s or lower", o.Model, o.Reasoning, to, want)
		}
		changed = changed || o.Model != from
	}
	if err == nil {
		err = context.DeadlineExceeded
	}
	if changed {
		back, stop := context.WithTimeout(t.ctx, min(modelStepTimeout, t.left()))
		defer stop()
		if berr := ms.SetModel(back, from, now); berr != nil {
			t.warn("the model could not be set back to %s at effort %s: %v", from, now, berr)
		}
	}
	return "", err
}
