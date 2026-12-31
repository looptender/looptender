package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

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
			s = &state.SilentRetry{Target: target, Since: t.now}
		default:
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

func (t *tick) queuedErrorFor(a adapter.Adapter, obs decide.Observation, target string) time.Duration {
	var q *state.QueuedError
	if old := t.st.QueuedError; old != nil && old.Target == target {
		copy := *old
		q = &copy
	}
	waiting := obs.State == decide.Error && obs.Queued > 0 && !obs.Retrying
	later, unread := false, false
	if waiting && obs.ErrorClass == decide.ErrRateLimit && !obs.ResetsAt.After(t.now) && !t.networkGated {
		t.undeliveredKept, t.unidentifiedKept, later, unread = t.undeliveredQueued(a)
	}
	scheduled := obs.ErrorClass == decide.ErrRateLimit && (later || obs.ResetsAt.IsZero() && !t.undeliveredKept && !t.unidentifiedKept || obs.ResetsAt.After(t.now))
	switch {
	case obs.RetryUnverified || obs.State == decide.Unknown || unread && q != nil && obs.ResetsAt.IsZero():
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

func (t *tick) stallAfterRetry(obs decide.Observation, target string, unchanged time.Duration) time.Duration {
	var r *state.StallRetry
	if old := t.st.StallRetry; old != nil && old.Target == target {
		copy := *old
		r = &copy
	}
	switch {
	case obs.RetryUnverified || obs.State == decide.Unknown:
	case obs.Retrying:
		r = &state.StallRetry{Target: target, Waiting: true}
	case obs.RetryExpired:
		r = nil
	case obs.State != decide.Active:
		r = nil
	case r != nil && r.Waiting:
		r.Waiting = false
		r.ResumedAt = t.now
	}
	if r != nil && !r.Waiting && !r.ResumedAt.IsZero() {
		unchanged = min(unchanged, max(time.Duration(0), t.now.Sub(r.ResumedAt)))
	}
	if !t.opts.DryRun {
		t.st.StallRetry = r
	}
	return unchanged
}
