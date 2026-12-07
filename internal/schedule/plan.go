package schedule

import "time"

// Reasons recorded on skipped and missed occurrences.
const (
	ReasonOverlap         = "overlap"
	ReasonUnknownOutcome  = "unknown_outcome"
	ReasonHeld            = "held"
	ReasonRevisionChanged = "revision_changed"
	ReasonSpacing         = "spacing"
	ReasonLate            = "late"
	ReasonCoalesced       = "coalesced"
	ReasonMissedRange     = "missed_range"
	ReasonExecutorGone    = "executor_gone"
	ReasonScheduleRemoved = "schedule_removed"
)

// maxRecordsPerPass bounds the slot records one evaluation writes for one
// schedule; earlier slots are summarised in a single record with a count.
const maxRecordsPerPass = 20

// slotCountLimit bounds how many slots one evaluation enumerates.
const slotCountLimit = 20000

// span is the start and end of one attempt.
type span struct{ start, end time.Time }

// planInput is everything the evaluation of one schedule depends on. It is
// gathered from the store; plan itself has no side effects.
type planInput struct {
	s   Schedule
	now time.Time
	// hold is the reason the schedule is held (ReasonUnknownOutcome or
	// ReasonHeld), or "".
	hold string
	// revisionChanged: the definition no longer matches the enabled revision.
	revisionChanged bool
	exists          func(id string) bool
	// lastStart is when the schedule's most recent attempt started.
	lastStart time.Time
	// busy are the schedule's attempts, for the overlap rule.
	busy []span
}

// plan judges the slots of one enabled schedule that fell due since its
// cursor. It returns the records to write, at most one occurrence to admit,
// and the new cursor. A clock that moved back judges nothing.
func plan(in planInput) (records []Occurrence, fire *Occurrence, through time.Time) {
	s := in.s
	through = s.EvaluatedThrough
	if !s.Enabled() {
		return nil, nil, through
	}
	since := s.EvaluatedThrough
	if s.EnabledAt.After(since) {
		since = s.EnabledAt
	}
	if !in.now.After(since) {
		return nil, nil, through
	}
	c, err := s.Trigger.compile()
	if err != nil {
		// A stored trigger this build cannot read never fires.
		return nil, nil, through
	}
	slots, total := c.slotsBetween(since, in.now, maxRecordsPerPass+1, slotCountLimit)
	through = in.now
	if total == 0 {
		return nil, nil, through
	}
	mk := func(slot time.Time, state, reason string) Occurrence {
		return Occurrence{ID: slotID(s.ID, slot), Schedule: s.ID, Kind: KindScheduled, Slot: slot, State: state, Reason: reason, Revision: s.EnabledRevision, Recorded: in.now}
	}
	blocked := func(slot time.Time) string {
		for _, b := range in.busy {
			if !slot.Before(b.start) && (b.end.IsZero() || !slot.After(b.end)) {
				return ReasonOverlap
			}
		}
		if in.hold != "" {
			return in.hold
		}
		if in.revisionChanged {
			return ReasonRevisionChanged
		}
		return ""
	}

	// Slots too early to keep individually are one summary record.
	if dropped := total - len(slots); dropped > 0 {
		state, reason := StateMissed, ReasonMissedRange
		if r := blocked(slots[0]); r != "" && r != ReasonOverlap {
			state, reason = StateSkipped, r
		}
		sum := mk(slots[0], state, reason)
		sum.ID = s.ID + "@before-" + slots[0].UTC().Format("20060102T1504Z")
		sum.Slot, sum.Count = time.Time{}, dropped
		if !in.exists(sum.ID) {
			records = append(records, sum)
		}
	}

	var open []time.Time
	for _, slot := range slots {
		if in.exists(slotID(s.ID, slot)) {
			continue
		}
		if r := blocked(slot); r != "" {
			records = append(records, mk(slot, StateSkipped, r))
			continue
		}
		open = append(open, slot)
	}
	if len(open) == 0 {
		return records, nil, through
	}
	latest := open[len(open)-1]
	var fired string
	switch {
	case s.Missed == MissedSkip && in.now.Sub(latest) >= OnTime:
		records = append(records, mk(latest, StateMissed, ReasonLate))
	case !in.lastStart.IsZero() && latest.Sub(in.lastStart) < MinSpacing:
		records = append(records, mk(latest, StateSkipped, ReasonSpacing))
	default:
		f := mk(latest, StateAdmitted, "")
		f.Attempt = f.ID + "#1"
		fire, fired = &f, f.ID
	}
	for _, slot := range open[:len(open)-1] {
		o := mk(slot, StateMissed, ReasonLate)
		if fired != "" && s.Missed == MissedCoalesce {
			o.Reason, o.FiredAs = ReasonCoalesced, fired
		}
		records = append(records, o)
	}
	return records, fire, through
}
