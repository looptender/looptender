package supervise

import (
	"context"
	"fmt"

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
	t.retryKept = t.cancelQueuedRetries(r, t.queuedRetries)
	if t.retryKept != "" {
		return false
	}
	t.queuedRetry = nil
	return true
}

func (t *tick) cancelQueuedRetries(r adapter.ProviderRetryReleaser, n int) string {
	for range n {
		ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
		cancelled, err := r.CancelProviderRetry(ctx)
		cancel()
		if err != nil {
			return fmt.Sprintf("BB's own queued retry was not confirmed as cancelled (%v)", err)
		}
		if !cancelled {
			return "BB's own queued retry was no longer there to cancel, so it may have started"
		}
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(turnRetryTimeout, t.left()))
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
