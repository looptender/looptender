package decide

import "time"

const PersonMoveTTL = 30 * time.Minute

type MoveVerdict string

const (
	MoveAllowed          MoveVerdict = "allowed"
	MoveStopped          MoveVerdict = "stopped"
	MoveHeld             MoveVerdict = "held"
	MoveExpired          MoveVerdict = "expired"
	MoveUnknownRoute     MoveVerdict = "unknown_route"
	MoveAlreadyThere     MoveVerdict = "already_there"
	MoveDeclined         MoveVerdict = "declined"
	MoveNewThreadPending MoveVerdict = "new_thread_pending"
	MoveNewThreadCap     MoveVerdict = "new_thread_cap"
	MoveNewThreadSpacing MoveVerdict = "new_thread_spacing"
	MoveNetworkDown      MoveVerdict = "network_down"
	MoveAdmission        MoveVerdict = "admission"
)

type MoveInput struct {
	Control          Control
	RequestAge       time.Duration
	Route            string
	Current          string
	Configured       bool
	Disabled         bool
	Obs              Observation
	RefusalStreak    int
	DeclineHeld      bool
	NewThread        bool
	NewThreadPending bool
	NewThreadGate    NewThreadVerdict
	NetworkDown      bool
	AdmissionDefer   bool
}

func PersonMove(in MoveInput) MoveVerdict {
	switch {
	case in.Control.Stop:
		return MoveStopped
	case !in.Control.Enabled || in.Control.Paused || in.Control.AwaitingUser || in.Control.Completed:
		return MoveHeld
	case in.RequestAge < 0 || in.RequestAge > PersonMoveTTL:
		return MoveExpired
	case in.Route == "" || !in.Configured || in.Disabled:
		return MoveUnknownRoute
	case in.Route == in.Current:
		return MoveAlreadyThere
	case (in.Obs.State == Error && Declined(in.Obs.ErrorClass)) || in.RefusalStreak > 0 || in.DeclineHeld:
		return MoveDeclined
	case in.NewThreadPending:
		return MoveNewThreadPending
	case in.NewThread && in.NewThreadGate == NewThreadCapped:
		return MoveNewThreadCap
	case in.NewThread && in.NewThreadGate == NewThreadTooSoon:
		return MoveNewThreadSpacing
	case in.NetworkDown:
		return MoveNetworkDown
	case in.AdmissionDefer:
		return MoveAdmission
	}
	return MoveAllowed
}

func (v MoveVerdict) Reason(route string) string {
	switch v {
	case MoveAllowed:
		return "a person asked to move this loop to " + route
	case MoveStopped:
		return "stop was requested, so the move to " + route + " was dropped"
	case MoveHeld:
		return "the loop is paused, disabled, completed or holding for a person, so the move to " + route + " was dropped"
	case MoveExpired:
		return "the move to " + route + " was asked for more than 30 minutes ago and was dropped"
	case MoveUnknownRoute:
		return route + " is not an enabled route of this loop, so nothing moved"
	case MoveAlreadyThere:
		return "the loop is already on " + route
	case MoveDeclined:
		return "the provider refused or restricted this loop, which a move never works around; nothing moved"
	case MoveNewThreadPending:
		return "a BB thread creation with an unknown outcome is on record; nothing moved"
	case MoveNewThreadCap:
		return route + " starts a new BB thread and this loop has started its maximum; nothing moved"
	case MoveNewThreadSpacing:
		return route + " starts a new BB thread and the last one was less than an hour ago; nothing moved"
	case MoveNetworkDown:
		return "the network is down, so the move to " + route + " was dropped"
	case MoveAdmission:
		return "the host is at its admission limit, so the move to " + route + " was dropped"
	}
	return "the move to " + route + " was dropped"
}
