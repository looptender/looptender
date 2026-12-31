package supervise

import (
	"context"
	"errors"
	"fmt"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const twoConversations = "; the loop was not handed off, so that two conversations do not do the same work"

func (t *tick) onlyRetryQueued(a adapter.Adapter, in decide.Input) bool {
	r, ok := a.(adapter.ProviderRetryReleaser)
	if !ok || !decide.QueuedRetryInTheWay(in) || in.Obs.Queued != 1 {
		return false
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	defer cancel()
	own, err := r.OwnRetry(ctx)
	switch {
	case err != nil:
		t.warn("what BB has queued could not be read, so the loop waits for it: %v", err)
		return false
	case own.Owner == decide.RetryUndelivered:
		t.warn("a message that was never delivered is queued on the conversation; it is kept, and the loop waits for it")
		return false
	case !own.Only() || !decide.RetryFarEnough(in.Failover, own.SendAt.Sub(t.now)):
		return false
	}
	if decide.BriefGate(t.releaseAttempts(own.ID), t.now, t.loop.Errors.MaxReprompts, t.loop.Errors.Backoff.Duration) != decide.BriefAllowed {
		t.warn("BB's own queued retry could not be cancelled earlier, so the loop waits for it for now")
		return false
	}
	t.queuedRetry, t.ownRetry = r, own
	return true
}

func (t *tick) undeliveredQueued(a adapter.Adapter) (undelivered, unread bool) {
	r, ok := a.(adapter.ProviderRetryCanceller)
	if !ok {
		return false, false
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	defer cancel()
	own, err := r.OwnRetry(ctx)
	if errors.As(err, new(adapter.ErrUnsupported)) {
		return false, false
	}
	return err == nil && own.Owner == decide.RetryUndelivered, err != nil
}

func (t *tick) releaseAttempts(id string) decide.BriefAttempts {
	if r := t.st.RetryRelease; r != nil && r.Retry == id {
		return decide.BriefAttempts{Failed: r.Failed, LastAt: r.LastAt}
	}
	return decide.BriefAttempts{}
}

func (t *tick) releaseQueuedRetry() bool {
	r := t.queuedRetry
	if r == nil {
		return true
	}
	if t.heldNow() {
		t.retryKept = "the loop was paused, stopped or held while this check ran, before anything was cancelled"
		return false
	}
	if pc := PersonClaimOf(t.loop.StateDir, t.now); pc != decide.PersonClaimNone {
		t.retryKept = personClaimError{claim: pc}.reason()
		return false
	}
	if why := t.cancelQueuedRetry(r); why != "" {
		t.retryKept = why + twoConversations
		a := decide.BriefRejected(t.releaseAttempts(t.ownRetry.ID), t.now)
		t.st.RetryRelease = &state.RetryRelease{Retry: t.ownRetry.ID, Failed: a.Failed, LastAt: a.LastAt}
		return false
	}
	t.queuedRetry, t.retryReleased, t.st.RetryRelease = nil, true, nil
	return true
}

func (t *tick) cancelQueuedRetry(r adapter.ProviderRetryReleaser) string {
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	cancelled, err := r.CancelOwnRetry(ctx, t.ownRetry)
	cancel()
	if err != nil {
		return fmt.Sprintf("BB's own queued retry was not confirmed as cancelled (%v)", err)
	}
	if !cancelled {
		return "BB's own queued retry was no longer the only thing queued, so nothing was cancelled"
	}
	ctx, cancel = context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	defer cancel()
	switch decide.RetryReleasedNow(r.ThreadOptions(ctx)) {
	case decide.RetryReleased:
		return ""
	case decide.RetryTurnRunning:
		return "BB's own queued retry was cancelled, but the conversation is running a turn"
	case decide.RetryMessageWaiting:
		return "BB's own queued retry was cancelled, but another message is queued on the conversation"
	}
	return "BB's own queued retry was cancelled, but the conversation could not be read afterwards"
}
