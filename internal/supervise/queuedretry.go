package supervise

import (
	"context"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func (t *tick) onlyRetryQueued(a adapter.Adapter, in decide.Input) bool {
	r, ok := a.(adapter.ProviderRetryReleaser)
	if !ok || !decide.QueuedRetryInTheWay(in) {
		return false
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
	defer cancel()
	pending, err := r.PendingProviderRetries(ctx)
	if err != nil {
		t.warn("BB's queued retries could not be read, so the loop waits for what is queued: %v", err)
		return false
	}
	n := pending.Count
	if n == 0 || n != in.Obs.Queued || n > maxProviderRetries || !decide.RetryFarEnough(in.Failover, pending.NextAt.Sub(t.now)) {
		return false
	}
	t.queuedRetry, t.queuedRetries = r, n
	return true
}

func (t *tick) releaseQueuedRetry() bool {
	r := t.queuedRetry
	if r == nil {
		return true
	}
	t.retryKept, _ = cancelQueuedRetries(t.ctx, t.left, t.queuedRetries, r.CancelProviderRetry, r.ThreadOptions)
	if t.retryKept != "" {
		return false
	}
	t.queuedRetry = nil
	return true
}

func cancelQueuedRetries(parent context.Context, left func() time.Duration, n int, cancelRetry func(context.Context) (bool, error), read func(context.Context) decide.ThreadOptions) (string, decide.RetryRelease) {
	for range n {
		ctx, cancel := context.WithTimeout(parent, min(turnRetryTimeout, left()))
		cancelled, err := cancelRetry(ctx)
		cancel()
		if err != nil {
			return fmt.Sprintf("BB's own queued retry was not confirmed as cancelled (%v)", err), decide.RetryUnconfirmed
		}
		if !cancelled {
			return "BB's own queued retry was no longer there to cancel, so it may have started", decide.RetryUnconfirmed
		}
	}
	ctx, cancel := context.WithTimeout(parent, min(turnRetryTimeout, left()))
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
