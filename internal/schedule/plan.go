package schedule

import "time"

const (
	ReasonOverlap           = "overlap"
	ReasonUnknownOutcome    = "unknown_outcome"
	ReasonHeld              = "held"
	ReasonRevisionChanged   = "revision_changed"
	ReasonSpacing           = "spacing"
	ReasonLate              = "late"
	ReasonCoalesced         = "coalesced"
	ReasonMissedRange       = "missed_range"
	ReasonExecutorGone      = "executor_gone"
	ReasonScheduleRemoved   = "schedule_removed"
	ReasonStoppedByExecutor = "stopped_by_executor"

	ReasonRouteOff               = "route_off"
	ReasonRouteMetered           = "route_metered"
	ReasonRouteBillingMismatch   = "route_billing_mismatch"
	ReasonRouteBillingUnreadable = "route_billing_unreadable"
	ReasonRouteProvider          = "route_provider_unsupported"
	ReasonRouteNotListed         = "route_not_listed"
	ReasonRouteListUnreadable    = "route_list_unreadable"
)

const maxRecordsPerPass = 20

const slotCountLimit = 20000

type span struct{ start, end time.Time }

type planInput struct {
	s               Schedule
	now             time.Time
	hold            string
	routeRefused    string
	revisionChanged bool
	exists          func(id string) bool
	lastStart       time.Time
	busy            []span
}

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
		if in.routeRefused != "" {
			return in.routeRefused
		}
		if in.revisionChanged {
			return ReasonRevisionChanged
		}
		return ""
	}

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
