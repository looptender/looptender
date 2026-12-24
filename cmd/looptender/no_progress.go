package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	rd "github.com/looptender/looptender/internal/rundiscovery"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/state"
)

type noProgressView struct {
	Availability string          `json:"availability"`
	Reason       string          `json:"reason,omitempty"`
	Since        *time.Time      `json:"since,omitempty"`
	SinceSeconds *int64          `json:"sinceSeconds,omitempty"`
	Baseline     bool            `json:"baseline,omitempty"`
	Messages     *noProgressFact `json:"messages,omitempty"`
	Errors       *noProgressFact `json:"errors,omitempty"`
	Held         *noProgressHeld `json:"held,omitempty"`
	Text         string          `json:"text"`
	Lines        []string        `json:"lines"`
}

type noProgressFact struct {
	Count       int  `json:"count"`
	AtLeast     bool `json:"atLeast"`
	FlagAfter   int  `json:"flagAfter"`
	Raised      bool `json:"raised"`
	coveredFrom time.Time
}

type noProgressHeld struct {
	Seconds        int64 `json:"seconds"`
	CoveredSeconds int64 `json:"coveredSeconds"`
	AtLeast        bool  `json:"atLeast"`
}

func noProgressOf(cfg *config.Config, st state.File, ctl control.File, j *incident.Journal, g *rungraph.Graph, now time.Time) noProgressView {
	v := noProgressView{Lines: []string{}}
	p := cfg.Loop.Progress
	since := st.ProgressChangedAt.UTC()
	switch {
	case len(p.Repositories) == 0:
		v.Availability, v.Reason, v.Text = "not_available", "no_progress_source", "Not available: no progress source is configured."
		return v
	case !ctl.Enabled || ctl.Stop || ctl.Completed:
		why := "off"
		switch {
		case ctl.Stop:
			why = "stopped"
		case ctl.Completed:
			why = "finished"
		}
		v.Availability, v.Text = "not_shown", "Not shown: the loop is "+why+"."
		return v
	case st.ProgressChangedAt.IsZero():
		v.Availability, v.Reason, v.Text = "not_available", "no_check", "Not available: no check has recorded its progress repositories yet."
		return v
	case since.After(now):
		v.Availability, v.Reason, v.Text = "not_available", "clock_behind", "Not available: the progress time is ahead of the clock of the computer running Looptender."
		return v
	case j == nil || g == nil:
		v.Availability, v.Reason, v.Text = "not_available", "history_unavailable", "Not available: its history could not be read."
		return v
	case noProgressLatest(j, g).After(now):
		v.Availability, v.Reason, v.Text = "not_available", "clock_behind", "Not available: some of its records are dated after the clock of the computer running Looptender."
		return v
	}
	v.Since, v.SinceSeconds, v.Baseline = &since, secondsSince(now, since), st.ProgressBaseline
	window := now.Sub(since)
	in := func(t time.Time) bool { return !t.Before(since) && !t.After(now) }

	covered := func(tiers ...string) time.Time {
		from := since
		for _, t := range tiers {
			var tp incident.TierPruned
			switch t {
			case incident.TierKey:
				tp = j.Pruned.Key
			case incident.TierCondition:
				tp = j.Pruned.Condition
			case incident.TierActivity:
				tp = j.Pruned.Activity
			case incident.TierRoutine:
				tp = j.Pruned.Routine
			}
			if tp.Count == 0 {
				continue
			}
			if tp.NewestAt == nil {
				return now
			}
			if tp.NewestAt.After(from) || tp.NewestAt.Equal(from) {
				from = *tp.NewestAt
			}
		}
		tiered := j.Pruned.Key.Count + j.Pruned.Condition.Count + j.Pruned.Activity.Count + j.Pruned.Routine.Count
		if j.Dropped > tiered {
			if len(j.Records) == 0 {
				return now
			}
			if first := j.Records[0].CheckStartedAt; first.After(from) {
				from = first
			}
		}
		return from
	}

	msgs := &noProgressFact{FlagAfter: p.SendsFlag(), coveredFrom: since}
	if g.Dropped.Attempts > 0 {
		switch {
		case len(g.Attempts) == 0:
			msgs.coveredFrom = now
		case g.Attempts[0].RecordedAt.After(since):
			msgs.coveredFrom = g.Attempts[0].RecordedAt
		}
	}
	attempted := map[time.Time]bool{}
	for _, a := range g.Attempts {
		attempted[a.RecordedAt] = true
		if !in(a.RecordedAt) || a.Mode == "turn_retry" {
			continue
		}
		switch a.Outcome {
		case rd.AdapterReturned:
			msgs.Count++
		case rd.Intent:
			msgs.AtLeast = true
		}
	}
	errs := &noProgressFact{FlagAfter: p.ErrorsFlag(), coveredFrom: covered(incident.TierKey, incident.TierCondition, incident.TierActivity, incident.TierRoutine)}
	if retriesFrom := covered(incident.TierKey, incident.TierCondition, incident.TierActivity); retriesFrom.After(msgs.coveredFrom) {
		msgs.coveredFrom = retriesFrom
	}
	for _, r := range j.Records {
		if r.Kind != "tick" || !in(r.CheckStartedAt) || r.DryRun || r.Outcome == "dry_run" {
			continue
		}
		n, partial := 1, false
		if c := r.Collapsed; c != nil && c.Count > 0 {
			if in(c.FirstAt) {
				n += int(c.Count)
			} else {
				partial = true
			}
		}
		retried := r.TurnRetry == "retried" || r.TurnRetry == "queued"
		if r.Action == "reprompt" {
			switch {
			case retried:
				msgs.Count += n
			case r.TurnRetry == "queue_unconfirmed":
				msgs.AtLeast = true
			}
		}
		prompted := r.Action == "wake" || r.Action == "nudge" || (r.Action == "reprompt" && (r.TurnRetry == "none" || r.TurnRetry == "" || r.TurnRetry == "nothing_to_retry" || r.TurnRetry == "unsupported"))
		if prompted && r.Outcome == "succeeded" && !attempted[r.CheckStartedAt] {
			msgs.AtLeast = true
		}
		if r.Observation.State == "error" || retried {
			errs.Count += n
			errs.AtLeast = errs.AtLeast || partial
		}
	}
	msgs.AtLeast = msgs.AtLeast || msgs.coveredFrom.After(since)
	errs.AtLeast = errs.AtLeast || errs.coveredFrom.After(since)
	msgs.Raised = msgs.FlagAfter > 0 && msgs.Count >= msgs.FlagAfter
	errs.Raised = errs.FlagAfter > 0 && errs.Count >= errs.FlagAfter
	v.Messages, v.Errors = msgs, errs
	v.Held = noProgressHeldOf(j, ctl, covered(incident.TierKey), since, now)

	span := dockSpan(window)
	last := func(d time.Duration) string {
		if d < 45*time.Second {
			return "the last minute"
		}
		return "the last " + dockSpan(d)
	}
	inSpan := "in " + span
	switch {
	case window < 45*time.Second:
		inSpan = "in the last minute"
	case v.Baseline:
		inSpan = "in at least " + span
	}
	count := func(f *noProgressFact, one, many string) string {
		s := dockPlural(f.Count, one, many)
		if f.AtLeast {
			s = "at least " + s
		}
		return s
	}
	flagAt := func(f *noProgressFact) string {
		if f.FlagAfter == 0 {
			return "this does not raise the flag"
		}
		return fmt.Sprintf("the flag is raised at %d", f.FlagAfter)
	}
	switch {
	case v.Baseline && window < 45*time.Second:
		v.Lines = append(v.Lines, "No change to its progress repositories since a check first recorded them, just now.")
	case v.Baseline:
		v.Lines = append(v.Lines, "No change to its progress repositories in at least "+span+", since a check first recorded them.")
	default:
		v.Lines = append(v.Lines, "Its progress repositories last changed "+dockAgo(now, since)+".")
	}
	v.Lines = append(v.Lines,
		dockCapital(count(msgs, "message", "messages"))+" sent since then (wakes, nudges, re-prompts, notices about failed lanes, and briefs sent on a move to another route or back); "+flagAt(msgs)+".",
		dockCapital(count(errs, "check", "checks"))+" since then found an error or retried the turn; "+flagAt(errs)+".")
	if h := v.Held; h != nil {
		held := "Held for a person for " + dockSpan(time.Duration(h.Seconds)*time.Second) + " of "
		tail := ""
		if h.Seconds == 0 {
			held, tail = "Not held for a person in ", "; a pause is a different hold and is not counted here"
		}
		if h.AtLeast {
			v.Lines = append(v.Lines, held+last(time.Duration(h.CoveredSeconds)*time.Second)+", which is as far back as its history covers"+tail+".")
		} else {
			v.Lines = append(v.Lines, held+last(window)+tail+".")
		}
	}
	raised := []string{}
	if msgs.Raised {
		raised = append(raised, count(msgs, "message", "messages"))
	}
	if errs.Raised {
		raised = append(raised, count(errs, "check that found an error or retried the turn", "checks that found an error or retried the turn"))
	}
	short := (msgs.AtLeast && msgs.FlagAfter > 0 && !msgs.Raised) || (errs.AtLeast && errs.FlagAfter > 0 && !errs.Raised)
	switch {
	case len(raised) > 0:
		v.Availability = "flagged"
		v.Text = "No progress: " + strings.Join(raised, " and ") + " with no recorded change to its repositories " + inSpan + "."
	case msgs.FlagAfter == 0 && errs.FlagAfter == 0:
		v.Availability, v.Text = "off", "Off: both of its no-progress thresholds are 0."
	case short:
		from := since
		for _, f := range []*noProgressFact{msgs, errs} {
			if f.AtLeast && f.FlagAfter > 0 && !f.Raised && f.coveredFrom.After(from) {
				from = f.coveredFrom
			}
		}
		v.Availability = "not_enough_history"
		if from.After(since) {
			v.Text = "Not enough history to tell: the retained history covers only " + last(now.Sub(from)) + "."
		} else {
			v.Text = "Not enough history to tell: whether some messages were sent could not be confirmed."
		}
	default:
		v.Availability = "clear"
		v.Text = "Clear: " + count(msgs, "message", "messages") + " and " + count(errs, "check", "checks") + " that found the session in error or retried its turn " + inSpan + " with no recorded change to its repositories."
	}
	return v
}

func noProgressLatest(j *incident.Journal, g *rungraph.Graph) time.Time {
	var latest time.Time
	later := func(t time.Time) {
		if t.After(latest) {
			latest = t
		}
	}
	for _, r := range j.Records {
		later(r.CheckStartedAt)
		if c := r.ControlChange; c != nil {
			later(c.SaveObservedAt)
		}
		if c := r.Collapsed; c != nil {
			later(c.LastAt)
		}
	}
	for _, tp := range []incident.TierPruned{j.Pruned.Key, j.Pruned.Condition, j.Pruned.Activity, j.Pruned.Routine} {
		if tp.NewestAt != nil {
			later(*tp.NewestAt)
		}
	}
	for _, a := range g.Attempts {
		later(a.RecordedAt)
	}
	return latest
}

func noProgressHeldOf(j *incident.Journal, ctl control.File, coveredFrom, since, now time.Time) *noProgressHeld {
	from := since
	if coveredFrom.After(from) {
		from = coveredFrom
	}
	h := &noProgressHeld{CoveredSeconds: int64(now.Sub(from) / time.Second), AtLeast: from.After(since)}
	type change struct {
		at            time.Time
		before, after bool
	}
	var changes []change
	for _, r := range j.Records {
		if r.ControlBefore == nil || r.ControlAfter == nil {
			continue
		}
		at := r.CheckStartedAt
		if c := r.ControlChange; c != nil && !c.SaveObservedAt.IsZero() {
			at = c.SaveObservedAt
		}
		if !at.After(from) || at.After(now) {
			continue
		}
		changes = append(changes, change{at, r.ControlBefore.AwaitingUser, r.ControlAfter.AwaitingUser})
	}
	held := ctl.AwaitingUser
	if len(changes) > 0 {
		held = changes[0].before
	}
	var total time.Duration
	for _, c := range changes {
		if held && c.at.After(from) {
			total += c.at.Sub(from)
		}
		from, held = c.at, c.after
	}
	if held && now.After(from) {
		total += now.Sub(from)
	}
	h.Seconds = int64(total / time.Second)
	return h
}

func (v *noProgressView) explainNoCheck(ctl control.File, a *progressAllowanceStatus) {
	if v.Availability != "not_available" || v.Reason != "no_check" {
		return
	}
	limit := a != nil && a.Error == "" && a.ChangedAt != nil
	switch {
	case ctl.Paused || ctl.AwaitingUser:
		v.Text = "Not counted yet: checks start this count only once they look at the session, and they do not while the loop is held."
	case limit && a.Due:
		v.Text = "Not counted yet: checks start this count only once they look at the session, and they stop before that while its no-progress limit is reached."
	case limit:
		v.Text = "Not counted yet: no check has looked at the session since this count began."
	default:
		return
	}
	if limit {
		v.Text += " The time without Git progress under its limits comes from the limit's own record."
	}
}

func noProgressText(np noProgressView, held string) string {
	if held != "" && np.Availability == "flagged" {
		return np.Text + " (recorded before the hold; the loop is held (" + held + "), so this is not current)"
	}
	return np.Text
}
