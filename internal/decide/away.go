package decide

import "time"

func DeclineSettled(declinedAt time.Time, o Observation, tellsTurnEnd bool, personAt time.Time) bool {
	if o.State != Idle || o.Gone {
		return false
	}
	if tellsTurnEnd {
		return o.TurnCompletedAt.After(declinedAt)
	}
	return personAt.After(declinedAt)
}

func SameDecline(declinedAt, resumedAt, lastSendAt time.Time) bool {
	return !declinedAt.IsZero() && resumedAt.After(declinedAt) && !lastSendAt.After(resumedAt)
}

func CarriesAwayLine(d Decision, in Input) bool {
	if in.AfterDecline || in.DeclineAcknowledged || in.RefusalStreak > 0 || Declined(in.Obs.ErrorClass) {
		return false
	}
	switch d.Action {
	case Wake:
		switch d.Reason {
		case IdleWakeReason, ReplyWakeReason, LaneSettledWakeReason, AssignmentWakeReason, LimitResetWakeReason:
			return true
		}
	case Nudge:
		return in.Obs.State == Active
	case Reprompt:
		if d.Reason == SpendAcknowledgedReason {
			return in.Obs.ErrorClass == ErrSpend
		}
		if d.Reason == TurnCapReason {
			return StoppedByTurnCap(in.Obs)
		}
		if d.Reason == StepTryReason || d.Reason == LimitPassedReason {
			return in.Obs.ErrorClass == ErrRateLimit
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
