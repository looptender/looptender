package supervise

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

const limitWaitEvent = "limit_wait"

const (
	limitWaitResetSlack = time.Hour
	limitWaitMaxReports = 3
)

func limitWaitEnded(before, after string, obs decide.Observation, now time.Time) bool {
	switch {
	case after != before:
		return true
	case obs.State == decide.Idle:
		return true
	case obs.State == decide.Active:
		return !obs.Retrying && !obs.RetryUnverified
	case obs.State == decide.Error:
		return !obs.ResetsAt.After(now)
	}
	return false
}

func (t *tick) reportLongLimitWait(target string, obs decide.Observation) {
	if t.opts.DryRun {
		return
	}
	kind := t.incidentLimitWait
	if t.res.Action != string(decide.None) || kind == "" {
		if t.st.StepWait == nil && limitWaitEnded(target, t.res.Target, obs, t.now) {
			t.st.LimitWaitReport = nil
		}
		return
	}
	if kind == decide.WaitResetSoon && t.handoffAvailable {
		return
	}
	threshold := t.loop.Errors.ReportWaitAfter.Duration
	resetIn := obs.ResetsAt.Sub(t.now)
	since := time.Time{}
	if w := t.st.StepWait; t.stepWait && w != nil {
		since = w.Since
	}
	if threshold <= 0 || since.IsZero() && (obs.ResetsAt.IsZero() || resetIn <= threshold) || !since.IsZero() && t.now.Sub(since) < threshold {
		return
	}
	subscribed := t.loop.Report.ReportsEvent(limitWaitEvent)
	reports, movedFrom := 0, time.Time{}
	if prev := t.st.LimitWaitReport; prev != nil && prev.Target == target {
		reports, movedFrom = prev.Reports, prev.ResetsAt
		if prev.Outcome == state.LimitWaitNotSubscribed {
			if !subscribed {
				return
			}
		} else if !since.IsZero() {
			if prev.Reports >= limitWaitMaxReports || prev.Since.Equal(since) {
				return
			}
		} else {
			margin := limitWaitResetSlack << max(0, prev.Reports-1)
			if prev.Reports >= limitWaitMaxReports || !obs.ResetsAt.After(prev.ResetsAt.Add(margin)) {
				return
			}
		}
	}
	reason := "no confirmed fallback"
	cause := decide.WaitNoFallback
	switch kind {
	case decide.WaitFailoverDisabled:
		reason, cause = "failover disabled", kind
	case decide.WaitRefusalUnrecovered:
		reason, cause = "a refusal on this route is unrecovered, so the work is not moved", kind
	}
	resetsAt := obs.ResetsAt.UTC()
	if !since.IsZero() {
		resetsAt = time.Time{}
	}
	rec := &state.LimitWaitReport{Target: target, ResetsAt: resetsAt, DetectedAt: t.now, Since: since, Outcome: state.LimitWaitNotSubscribed, Reason: string(cause), Reports: reports, ReportSection: "present"}
	if t.loop.Report == nil {
		rec.ReportSection = "none"
	}
	if !subscribed {
		t.st.LimitWaitReport = rec
		t.incidentLimitWaitReport = rec.Outcome
		return
	}
	rec.Outcome, rec.Reports = state.LimitWaitRequested, reports+1
	if !t.canReport(limitWaitEvent) {
		t.warn("report %s put off to the next check: the network is down or no time is left in this one", limitWaitEvent)
		return
	}
	saved, err := state.Load(t.loop.StateDir)
	if err == nil {
		saved.LimitWaitReport = rec
		err = state.Save(t.loop.StateDir, saved)
	}
	if err != nil {
		t.warn("report %s: not sent because the wait could not be recorded", limitWaitEvent)
		return
	}
	t.st.LimitWaitReport = rec
	text := fmt.Sprintf("%s: %s is waiting on a provider limit that resets in about %s, and no handoff is possible (%s). keepgoing keeps checking and continues when the limit lifts; a person may want to retarget or review failover.",
		t.loop.Name, target, resetIn.Round(time.Minute), reason)
	data := map[string]any{"target": target, "resetsAt": rec.ResetsAt, "reason": string(cause), "reportWaitAfter": threshold.String(), "report": rec.Reports}
	if !since.IsZero() {
		text = fmt.Sprintf("%s: %s has been waiting on a provider limit for about %s, the provider reported no reset time, and no other route can take over yet. keepgoing keeps checking the routes and tries this one again from time to time; a person may want to add a route or review failover.",
			t.loop.Name, target, t.now.Sub(since).Round(time.Minute))
		data["waitingSince"] = since.UTC()
		delete(data, "resetsAt")
	} else if rec.Reports > 1 && !movedFrom.IsZero() {
		text += " The reported reset has moved later since the last report for this wait."
	}
	ctx, cancel, ok := t.reportContext(limitWaitEvent, text)
	if !ok {
		return
	}
	defer cancel()
	err = t.opts.Reporter.Report(ctx, report.Event{Type: limitWaitEvent, Loop: t.loop.Name, Text: text, At: t.now,
		Data: data})
	if err != nil {
		rec.Outcome = state.LimitWaitFailed
		t.warn("report %s: %v", limitWaitEvent, err)
	}
	t.incidentLimitWaitReport = rec.Outcome
}
