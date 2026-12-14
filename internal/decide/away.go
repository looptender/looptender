package decide

import "time"

func DeclineSettled(declinedAt, awaySince time.Time, o Observation) bool {
	if o.State != Idle || o.Gone {
		return false
	}
	if o.TurnEndUntold {
		return awaySince.After(declinedAt)
	}
	return o.TurnCompletedAt.After(declinedAt)
}

func CarriesAwayLine(d Decision, in Input) bool {
	if in.AfterDecline || in.DeclineAcknowledged || in.RefusalStreak > 0 || Declined(in.Obs.ErrorClass) {
		return false
	}
	switch d.Action {
	case Wake:
		switch d.Reason {
		case IdleWakeReason, ReplyWakeReason, LaneSettledWakeReason, AssignmentWakeReason:
			return true
		}
	case Nudge:
		return in.Obs.State == Active
	case Reprompt:
		if d.Reason == SpendAcknowledgedReason {
			return in.Obs.ErrorClass == ErrSpend
		}
		switch class := classOrUnknown(in.Obs.ErrorClass); class {
		case ErrNone, ErrRateLimit, ErrAuth, ErrOverloaded, ErrNetwork, ErrUnknown, ErrSpend:
			return d.Reason == "error: "+string(class)
		}
	case Handoff, SwitchBack:
		return true
	}
	return false
}
