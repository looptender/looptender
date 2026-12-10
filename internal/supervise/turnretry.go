package supervise

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const (
	turnRetryRefused          = "refused"
	turnRetryUnsupported      = "unsupported"
	turnRetryNotInError       = "not_in_error"
	turnRetryQueueUnconfirmed = "queue_unconfirmed"
)

const turnRetryMaxNoOps = 3

const turnRetryMode = "turn_retry"

const (
	turnRetryTimeout   = 12 * time.Second
	turnRecheckTimeout = 10 * time.Second
)

func (t *tick) retryTurn(a adapter.Adapter, r adapter.TurnRetrier, d decide.Decision) (done bool, err error) {
	seq, err := t.reserveSend(string(d.Action), t.res.Target)
	if err != nil {
		return true, err
	}
	t.res.Recovery = string(decide.RecoverByTurnRetry)
	attempt := t.graphBegin(t.res.Target, string(d.Action), turnRetryMode, prompt.Message{})
	ctx, cancel := context.WithTimeout(t.ctx, turnRetryTimeout)
	res, err := r.RetryFailedTurn(ctx)
	cancel()
	graphOutcome := "adapter_returned"
	if err != nil {
		graphOutcome = "adapter_error"
	}
	t.graphFinish(attempt, graphOutcome)

	outcome := string(res.Outcome)
	var unsupported adapter.ErrUnsupported
	fallBack := false
	switch {
	case errors.As(err, &unsupported):
		outcome, err, fallBack = turnRetryUnsupported, nil, true
	case err != nil:
		outcome = turnRetryRefused
	case res.Outcome == adapter.TurnRetryNothing:
		ctx, cancel := context.WithTimeout(t.ctx, turnRecheckTimeout)
		failed, checkErr := r.StillFailed(ctx)
		cancel()
		if checkErr == nil && failed {
			fallBack = true
		} else {
			outcome = turnRetryNotInError
		}
	}
	if outcome == string(adapter.TurnRetryAlreadyQueued) {
		t.turnRetryAlreadyQueued = true
		t.st.TurnRetryNoOps++
		if t.st.TurnRetryNoOps > turnRetryMaxNoOps {
			ctx, cancel := context.WithTimeout(t.ctx, turnRecheckTimeout)
			failed, checkErr := r.StillFailed(ctx)
			cancel()
			if checkErr == nil && failed {
				outcome, fallBack, t.turnRetryAlreadyQueued = turnRetryQueueUnconfirmed, true, false
			}
		}
	}
	t.incidentTurnRetry = outcome
	t.st.LastTurnRetry = &state.TurnRetry{CheckAt: t.now, Target: t.res.Target, Outcome: outcome, Attempt: res.Attempt}
	if fallBack {
		return false, nil
	}
	defer func() { t.reserve = max(0, t.reserve-reserveSend) }()

	if outcome == turnRetryNotInError || outcome == string(adapter.TurnRetryAlreadyQueued) {
		if err := state.RefundSend(t.loop.StateDir, t.loop.Limits.MaxSends, seq); err != nil {
			return true, err
		}
		if outcome == turnRetryNotInError {
			t.warn("no failed turn to retry on %s and it is no longer in error; nothing was sent", t.res.Target)
		} else {
			t.warn("a retry of the failed turn is already queued on %s; nothing was sent", t.res.Target)
		}
		return true, nil
	}
	c := decide.Attempted(d.Action, decide.Counters{
		Nudges: t.st.Nudges, Reprompts: t.st.Reprompts, LastSendAt: t.st.LastSendAttemptAt, LastRepromptAt: t.st.LastRepromptAt,
	}, t.now)
	t.st.Nudges, t.st.Reprompts, t.st.LastSendAttemptAt, t.st.LastRepromptAt = c.Nudges, c.Reprompts, c.LastSendAt, c.LastRepromptAt
	if err != nil {
		return true, err
	}
	what := "retried the failed turn on"
	if res.Outcome == adapter.TurnRetryQueued {
		what = "queued a retry of the failed turn on"
	}
	data := map[string]any{"recovery": string(decide.RecoverByTurnRetry), "delivery": outcome}
	if res.Attempt > 0 {
		data["attempt"] = res.Attempt
	}
	t.report(string(d.Action), fmt.Sprintf("%s: %s %s without a new prompt (%s)", t.loop.Name, what, t.res.Target, d.Reason), data)
	return true, t.childNoticeAfterRetry(a, d)
}

func (t *tick) childNoticeAfterRetry(a adapter.Adapter, d decide.Decision) error {
	childErrors := decide.ChildErrorNote(t.decisionInput, d)
	if childErrors == 0 {
		return nil
	}
	if _, err := t.reserveSend("child_notice", t.res.Target, t.st.ChildErrorNoticeFor); err != nil {
		t.warn("errored-children notice not sent after the turn retry: %v", err)
		return nil
	}
	err := t.send(a, prompt.ChildErrorsOnlyRetried(childErrors, t.decisionInput.Obs.ActiveChildren, t.lanesRetried), adapter.ModeAuto, t.res.Target, string(d.Action))
	t.childNoticeSent(childErrors, err)
	if err != nil {
		t.warn("errored-children notice after the turn retry: %v", err)
	}
	return nil
}
