package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// retrySilentFor tracks how long the active target has been observed with an
// expired retry notice. Unverified observations keep the episode. Like the
// stall clock, it does not count an outage or a gap in which no check ran.
func (t *tick) retrySilentFor(obs decide.Observation, target string) time.Duration {
	var s *state.SilentRetry
	if old := t.st.SilentRetry; old != nil && old.Target == target {
		copy := *old
		s = &copy
	}
	switch {
	case obs.RetryUnverified || obs.State == decide.Unknown:
	case obs.State == decide.Active && obs.RetryExpired:
		switch {
		case s == nil || t.networkGated || t.outageKnown():
			// With the network down the silence says nothing about the
			// provider: the clock starts again when it is back.
			s = &state.SilentRetry{Target: target, Since: t.now}
		default:
			// Time in which no check ran is not counted either.
			if s.Since = s.Since.Add(t.missedTime()); s.Since.After(t.now) {
				s.Since = t.now
			}
		}
	default:
		s = nil
	}
	if !t.opts.DryRun {
		t.st.SilentRetry = s
	}
	if s == nil || !(obs.State == decide.Active && obs.RetryExpired) {
		return 0
	}
	return max(time.Duration(0), t.now.Sub(s.Since))
}

// queuedErrorFor is how long the errored target has had messages queued that
// it has not dispatched. Like retrySilentFor, time without a check or with the
// network down is not counted. Time between checks that could not see the
// target (unknown status or unverified retry evidence) is not counted either,
// and such a check clears nothing.
//
// The clock stays at zero while the host may be holding the queue on purpose:
// a fresh provider retry notice, or a rate limit whose structured reset is
// still ahead or not known. BB queues its retry of a limited turn to be sent
// after the reset, and a pooled route reports no reset looptender can see, so
// such a queue is not bounded here.
func (t *tick) queuedErrorFor(obs decide.Observation, target string) time.Duration {
	var q *state.QueuedError
	if old := t.st.QueuedError; old != nil && old.Target == target {
		copy := *old
		q = &copy
	}
	waiting := obs.State == decide.Error && obs.Queued > 0 && !obs.Retrying
	scheduled := obs.ErrorClass == decide.ErrRateLimit && (obs.ResetsAt.IsZero() || obs.ResetsAt.After(t.now))
	switch {
	case obs.RetryUnverified || obs.State == decide.Unknown:
		if q != nil && !t.st.CheckedAt.IsZero() && t.now.After(t.st.CheckedAt) {
			if q.Since = q.Since.Add(t.now.Sub(t.st.CheckedAt)); q.Since.After(t.now) {
				q.Since = t.now
			}
		}
	case waiting:
		switch {
		case q == nil || scheduled || t.networkGated || t.outageKnown():
			q = &state.QueuedError{Target: target, Since: t.now}
		default:
			if q.Since = q.Since.Add(t.missedTime()); q.Since.After(t.now) {
				q.Since = t.now
			}
		}
	default:
		q = nil
	}
	if !t.opts.DryRun {
		t.st.QueuedError = q
	}
	if q == nil || !waiting {
		return 0
	}
	return max(time.Duration(0), t.now.Sub(q.Since))
}

// stallAfterRetry grants one ordinary stall interval when a previously observed
// retry ends while the same target remains active. Git progress, nudges already
// spent, and hard bounds are unchanged. Unknown evidence is not recovery.
func (t *tick) stallAfterRetry(obs decide.Observation, target string, unchanged time.Duration) time.Duration {
	var r *state.StallRetry
	if old := t.st.StallRetry; old != nil && old.Target == target {
		copy := *old
		r = &copy
	}
	switch {
	case obs.RetryUnverified || obs.State == decide.Unknown:
		// Keep the pending episode; Decide withholds work independently.
	case obs.Retrying:
		r = &state.StallRetry{Target: target, Waiting: true}
	case obs.RetryExpired:
		// The retry went silent; that is not a recovery and earns no grace.
		r = nil
	case obs.State != decide.Active:
		r = nil
	case r != nil && r.Waiting:
		r.Waiting = false
		r.ResumedAt = t.now
	}
	if r != nil && !r.Waiting && !r.ResumedAt.IsZero() {
		// Clamp the elapsed grace to zero if the wall clock moved backwards.
		unchanged = min(unchanged, max(time.Duration(0), t.now.Sub(r.ResumedAt)))
	}
	if !t.opts.DryRun {
		t.st.StallRetry = r
	}
	return unchanged
}
