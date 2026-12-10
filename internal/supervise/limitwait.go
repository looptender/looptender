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
		if limitWaitEnded(target, t.res.Target, obs, t.now) {
			t.st.LimitWaitReport = nil
		}
		return
	}
	if kind == decide.WaitResetSoon && t.handoffAvailable {
		return
	}
	threshold := t.loop.Errors.ReportWaitAfter.Duration
	resetIn := obs.ResetsAt.Sub(t.now)
	if threshold <= 0 || obs.ResetsAt.IsZero() || resetIn <= threshold {
		return
	}
	subscribed := t.loop.Report.ReportsEvent(limitWaitEvent)
	reports := 0
	if prev := t.st.LimitWaitReport; prev != nil && prev.Target == target {
		reports = prev.Reports
		if prev.Outcome == state.LimitWaitNotSubscribed {
			if !subscribed {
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
	rec := &state.LimitWaitReport{Target: target, ResetsAt: obs.ResetsAt.UTC(), DetectedAt: t.now, Outcome: state.LimitWaitNotSubscribed, Reason: string(cause), Reports: reports, ReportSection: "present"}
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
	if rec.Reports > 1 {
		text += " The reported reset has moved later since the last report for this wait."
	}
	ctx, cancel, ok := t.reportContext(limitWaitEvent, text)
	if !ok {
		return
	}
	defer cancel()
	err = t.opts.Reporter.Report(ctx, report.Event{Type: limitWaitEvent, Loop: t.loop.Name, Text: text, At: t.now,
		Data: map[string]any{"target": target, "resetsAt": rec.ResetsAt, "reason": string(cause), "reportWaitAfter": threshold.String(), "report": rec.Reports}})
	if err != nil {
		rec.Outcome = state.LimitWaitFailed
		t.warn("report %s: %v", limitWaitEvent, err)
	}
	t.incidentLimitWaitReport = rec.Outcome
}
