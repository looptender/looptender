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
	case own.Owner.NeverDelivered():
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

func (t *tick) undeliveredQueued(a adapter.Adapter) (undelivered, unidentified, later, unread bool) {
	r, ok := a.(adapter.ProviderRetryCanceller)
	if !ok {
		return false, false, false, false
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	defer cancel()
	own, err := r.OwnRetry(ctx)
	if errors.As(err, new(adapter.ErrUnsupported)) {
		return false, false, false, false
	}
	if err != nil {
		return false, false, false, true
	}
	unidentified = own.Owner == decide.RetryUnproven
	later = unidentified && own.SendAt.After(t.now)
	return own.Owner.NeverDelivered(), unidentified && !later, later, false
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
	cancelOwn := func(ctx context.Context) (bool, error) { return r.CancelOwnRetry(ctx, t.ownRetry) }
	if why, _ := cancelReadRetry(t.ctx, t.left, cancelOwn, r.ThreadOptions); why != "" {
		t.retryKept = why + twoConversations
		a := decide.BriefRejected(t.releaseAttempts(t.ownRetry.ID), t.now)
		t.st.RetryRelease = &state.RetryRelease{Retry: t.ownRetry.ID, Failed: a.Failed, LastAt: a.LastAt}
		return false
	}
	t.queuedRetry, t.retryReleased, t.st.RetryRelease = nil, true, nil
	return true
}

func cancelReadRetry(parent context.Context, left func() time.Duration, cancelRetry func(context.Context) (bool, error), read func(context.Context) decide.ThreadOptions) (string, decide.RetryRelease) {
	ctx, cancel := context.WithTimeout(parent, min(turnRetryTimeout, left()))
	cancelled, err := cancelRetry(ctx)
	cancel()
	if err != nil {
		return fmt.Sprintf("BB's own queued retry was not confirmed as cancelled (%v)", err), decide.RetryUnconfirmed
	}
	if !cancelled {
		return "BB's own queued retry was no longer the only thing queued, so nothing was cancelled", decide.RetryNotCancelled
	}
	ctx, cancel = context.WithTimeout(parent, min(turnRetryTimeout, left()))
	defer cancel()
	after := decide.RetryReleasedNow(read(ctx))
	switch after {
	case decide.RetryReleased:
		return "", after
	case decide.RetryTurnRunning:
		return "BB's own queued retry was cancelled, but the conversation is running a turn", after
	case decide.RetryMessageWaiting:
		return "BB's own queued retry was cancelled, but another message is queued on the conversation", after
	}
	return "BB's own queued retry was cancelled, but the conversation could not be read afterwards", after
}
