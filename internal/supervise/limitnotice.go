package supervise

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

const limitNoticeSpacing = time.Hour

func (t *tick) tellLimitWaitBegan(target string, obs decide.Observation) {
	if t.opts.DryRun {
		return
	}
	kind := t.incidentLimitWait
	waiting := t.res.Action == string(decide.None) && kind != ""
	if !waiting && (t.st.StepWait != nil || !limitWaitEnded(target, t.res.Target, obs, t.now)) {
		return
	}
	told, err := state.LoadLimitNotice(t.loop.StateDir)
	if err != nil {
		if waiting {
			t.warn("report %s: whether this wait was already told could not be read, so it is not told now: %v", limitWaitEvent, err)
		}
		return
	}
	if !waiting {
		if told != nil && !told.Ended {
			told.Ended = true
			t.saveLimitNotice(told)
		}
		return
	}
	if kind == decide.WaitResetSoon && (t.handoffAvailable || t.anotherRouteIsOn(target)) {
		return
	}
	if !t.loop.Report.ReportsEvent(limitWaitEvent) || told != nil && (!told.Ended && told.Target == target || t.now.Sub(told.At) < limitNoticeSpacing) {
		return
	}
	next := &state.LimitNotice{Target: target, At: t.now}
	if long := t.st.LimitWaitReport; long != nil && long.Target == target && long.Outcome != state.LimitWaitNotSubscribed {
		t.saveLimitNotice(next)
		return
	}
	if !t.canReport(limitWaitEvent) {
		t.warn("report %s put off to the next check: the network is down or no time is left in this one", limitWaitEvent)
		return
	}
	if !t.saveLimitNotice(next) {
		return
	}
	text, data := t.limitWaitBegan(target, kind, obs)
	ctx, cancel, ok := t.reportContext(limitWaitEvent, text)
	if !ok {
		return
	}
	defer cancel()
	if err := t.opts.Reporter.Report(ctx, report.Event{Type: limitWaitEvent, Loop: t.loop.Name, Text: text, At: t.now, Data: data}); err != nil {
		t.warn("report %s: %v", limitWaitEvent, err)
	}
}

func (t *tick) saveLimitNotice(n *state.LimitNotice) bool {
	if err := state.SaveLimitNotice(t.loop.StateDir, n); err != nil {
		t.warn("report %s: the start or end of a wait could not be recorded: %v", limitWaitEvent, err)
		return false
	}
	return true
}

func (t *tick) limitWaitBegan(target string, kind decide.LimitWait, obs decide.Observation) (string, map[string]any) {
	other := t.anotherRouteIsOn(target)
	cause, why := decide.WaitNoFallback, "no other route is set up"
	switch {
	case kind == decide.WaitFailoverDisabled:
		cause, why = kind, "moving to another route is off for this error"
	case kind == decide.WaitRefusalUnrecovered:
		cause, why = kind, "a refusal on this route is unrecovered, so the work is not moved"
	case other:
		why = "no other route is ready"
	}
	text := fmt.Sprintf("%s: %s is at a usage limit and no other route can take over (%s). ", t.loop.Name, target, why)
	data := map[string]any{"target": target, "reason": string(cause), "start": true}
	tryAt := obs.ResetsAt
	if w := t.st.StepWait; t.stepWait && w != nil {
		tryAt = w.NextTry(t.returnPolicy())
		text += fmt.Sprintf("The provider reported no reset time. Looptender tries this route again in about %s (%s), then less often, and checks the other routes too.", spanWords(tryAt.Sub(t.now)), clockUTC(tryAt))
	} else {
		if tryAt.IsZero() {
			text += "The provider reported no reset time. Looptender waits for the limit to end and tries again then."
		} else {
			data["resetsAt"] = tryAt.UTC()
			text += fmt.Sprintf("Looptender waits for the limit to reset in about %s (%s) and tries again then.", spanWords(tryAt.Sub(t.now)), clockUTC(tryAt))
		}
		if cause == decide.WaitNoFallback && other {
			text += " If another route is ready before that, the loop moves to it."
		}
	}
	if !tryAt.IsZero() {
		data["tryAgainAt"] = tryAt.UTC()
	}
	return text + " You need not do anything.", data
}

func spanWords(d time.Duration) string {
	minutes := max(int(d.Round(time.Minute)/time.Minute), 1)
	words := []string{}
	for _, part := range []struct {
		n    int
		unit string
	}{{minutes / 60, "hour"}, {minutes % 60, "minute"}} {
		switch {
		case part.n == 1:
			words = append(words, "1 "+part.unit)
		case part.n > 1:
			words = append(words, fmt.Sprintf("%d %ss", part.n, part.unit))
		}
	}
	return strings.Join(words, " ")
}

func clockUTC(at time.Time) string { return at.UTC().Format("2006-01-02 15:04 UTC") }

func (t *tick) anotherRouteIsOn(target string) bool {
	if target != state.Primary {
		return true
	}
	if t.fb == nil {
		return false
	}
	for _, c := range t.fb.Candidates {
		if !c.Disabled && !sameLimitGroup(t.loop.PrimaryCandidate(), c) {
			return true
		}
	}
	return false
}

func sameLimitGroup(a, b config.Candidate) bool { return a.Group != "" && a.Group == b.Group }
