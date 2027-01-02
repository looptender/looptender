package decide

import "time"

func StartRequestedLanes(d Decision, obs Observation, inWindow bool, now time.Time) bool {
	switch d.Action {
	case None, Wake, Nudge:
	default:
		return false
	}
	if obs.Gone || obs.State != Idle && obs.State != Active {
		return false
	}
	return inWindow && !obs.AwaitingInput && len(obs.AwaitingChildren) == 0 && !obs.ResetsAt.After(now)
}

func ControlAdmitsLanes(c Control) bool {
	return c.Enabled && !c.Stop && !c.Paused && !c.AwaitingUser && !c.Completed
}

func NativeLaneMoveAllowed(c Control, coordinator Observation) bool {
	if !ControlAdmitsLanes(c) || coordinator.Gone || coordinator.SessionLost || coordinator.AwaitingInput || coordinator.DeferredInteraction || len(coordinator.AwaitingChildren) > 0 || coordinator.ChildrenUnverified || Declined(coordinator.ErrorClass) {
		return false
	}
	switch coordinator.State {
	case Idle, Active:
		return true
	case Error:
		return coordinator.ErrorClass == ErrRateLimit
	}
	return false
}
