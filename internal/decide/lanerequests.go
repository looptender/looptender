package decide

import "time"

func StartRequestedLanes(d Decision, obs Observation, inWindow bool, now time.Time) bool {
	switch d.Action {
	case None, Wake, Nudge:
	default:
		return false
	}
	if obs.State != Idle && obs.State != Active {
		return false
	}
	return inWindow && !obs.AwaitingInput && len(obs.AwaitingChildren) == 0 && !obs.ResetsAt.After(now)
}

func ControlAdmitsLanes(c Control) bool {
	return c.Enabled && !c.Stop && !c.Paused && !c.AwaitingUser && !c.Completed
}
