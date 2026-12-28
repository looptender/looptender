package decide

import "time"

const PersonMoveTTL = 30 * time.Minute

type MoveVerdict string

const (
	MoveAllowed            MoveVerdict = "allowed"
	MoveStopped            MoveVerdict = "stopped"
	MoveHeld               MoveVerdict = "held"
	MoveExpired            MoveVerdict = "expired"
	MoveObservedOnly       MoveVerdict = "observed_only"
	MoveUnknownRoute       MoveVerdict = "unknown_route"
	MoveAlreadyThere       MoveVerdict = "already_there"
	MoveMovedAway          MoveVerdict = "moved_away"
	MoveCheckHeld          MoveVerdict = "check_held"
	MoveSkipOnce           MoveVerdict = "skip_once"
	MoveDeclined           MoveVerdict = "declined"
	MoveProviderRestricted MoveVerdict = "provider_restricted"
	MoveAccountHeld        MoveVerdict = "account_held"
	MoveNewThreadPending   MoveVerdict = "new_thread_pending"
	MoveNewThreadCap       MoveVerdict = "new_thread_cap"
	MoveNewThreadSpacing   MoveVerdict = "new_thread_spacing"
	MoveNetworkDown        MoveVerdict = "network_down"
	MoveAdmission          MoveVerdict = "admission"
	MoveNotIssued          MoveVerdict = "not_issued"
	MovePersonCountBad     MoveVerdict = "person_count_unreadable"
)

type MoveInput struct {
	Control                  Control
	NotIssued                bool
	GrantExpired             bool
	RequestAge               time.Duration
	Route                    string
	From                     string
	Current                  string
	ObservedOnly             bool
	Decided                  Action
	SkipHandoffOnce          bool
	Configured               bool
	Disabled                 bool
	Obs                      Observation
	RefusalStreak            int
	DeclineHeld              bool
	ProviderRestricted       bool
	TargetProviderRestricted bool
	AccountHeld              bool
	TargetAccountHeld        bool
	NewThread                bool
	NewThreadPending         bool
	NewThreadGate            NewThreadVerdict
	NetworkDown              bool
	AdmissionDefer           bool
}

func PersonMove(in MoveInput) MoveVerdict {
	switch {
	case in.Control.Stop:
		return MoveStopped
	case !in.Control.Enabled || in.Control.Paused || in.Control.AwaitingUser || in.Control.Completed:
		return MoveHeld
	case in.NotIssued:
		return MoveNotIssued
	case in.GrantExpired || in.RequestAge < 0 || in.RequestAge > PersonMoveTTL:
		return MoveExpired
	case in.ObservedOnly:
		return MoveObservedOnly
	case in.Route == "" || !in.Configured || in.Disabled:
		return MoveUnknownRoute
	case in.Route == in.Current:
		return MoveAlreadyThere
	case in.From == "" || in.From != in.Current:
		return MoveMovedAway
	case (in.Obs.State == Error && Declined(in.Obs.ErrorClass)) || in.RefusalStreak > 0 || in.DeclineHeld:
		return MoveDeclined
	case in.ProviderRestricted || in.TargetProviderRestricted:
		return MoveProviderRestricted
	case in.AccountHeld || in.TargetAccountHeld:
		return MoveAccountHeld
	case in.Decided != None && in.Decided != Wake && in.Decided != Nudge:
		return MoveCheckHeld
	case in.SkipHandoffOnce:
		return MoveSkipOnce
	case in.NewThreadPending:
		return MoveNewThreadPending
	case in.NewThread && in.NewThreadGate == NewThreadPersonCountUnknown:
		return MovePersonCountBad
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
	case MoveObservedOnly:
		return "this loop's route is observed only; looptender does not send on it, so a move is not offered yet"
	case MoveUnknownRoute:
		return route + " is not an enabled route of this loop, so nothing moved"
	case MoveAlreadyThere:
		return "the loop is already on " + route
	case MoveMovedAway:
		return "the loop left the route the move was reviewed from, so the move to " + route + " was dropped"
	case MoveCheckHeld:
		return "this check decided something other than waiting, so the move to " + route + " was dropped"
	case MoveSkipOnce:
		return "a person resumed after a brief that may have been delivered, so no route is briefed on this check and the move to " + route + " was dropped"
	case MoveDeclined:
		return "the provider refused or restricted this loop, which a move never works around; nothing moved"
	case MoveProviderRestricted:
		return "that route's provider is under a provider-wide restriction, which a move never works around; nothing moved"
	case MoveAccountHeld:
		return "an account this move leaves or reaches is held after a plan or billing refusal, or the record of held accounts cannot be read; nothing moved"
	case MoveNewThreadPending:
		return "a BB thread creation with an unknown outcome is on record; nothing moved"
	case MoveNotIssued:
		return "a move request that no person's Looptender Studio session issued was found and dropped; nothing moved"
	case MovePersonCountBad:
		return "the count of threads started by a person's move cannot be read, so no move starts a new BB thread until a person renews it in Looptender Studio; nothing moved"
	case MoveNewThreadCap:
		return route + " starts a new BB thread and this loop has started its maximum by a person's move; a person renews that in Looptender Studio; nothing moved"
	case MoveNewThreadSpacing:
		return route + " starts a new BB thread and the last one was less than an hour ago; nothing moved"
	case MoveNetworkDown:
		return "the network is down, so the move to " + route + " was dropped"
	case MoveAdmission:
		return "the host is at its admission limit, so the move to " + route + " was dropped"
	}
	return "the move to " + route + " was dropped"
}
