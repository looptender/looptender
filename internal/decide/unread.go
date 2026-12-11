package decide

const (
	DefaultUnreadChecks = 3
	MaxUnreadChecks     = 20
)

const UnreadTreatedUnchangedNote = "; a worktree Git could not read for progress.unread_worktree_checks checks in a row was treated as unchanged (see status)"

type UnreadInput struct {
	Reached       bool
	Unread        int
	ShortestRun   int
	Deferred      int
	GitMoved      bool
	Bound         int
	RecordUnknown bool
}

type UnreadVerdict struct {
	Hold             bool
	Defer            bool
	AssumedUnchanged bool
	Deferred         int
}

func (in UnreadInput) bound() int {
	if in.Bound <= 0 {
		return DefaultUnreadChecks
	}
	return in.Bound
}

func UnreadDeferrals(in UnreadInput) int {
	deferred := max(in.Deferred, 0)
	if in.GitMoved {
		deferred = 0
	}
	if in.RecordUnknown {
		deferred = max(deferred, in.bound()-1)
	}
	return deferred
}

func UnreadHold(in UnreadInput) UnreadVerdict {
	bound := in.bound()
	deferred := UnreadDeferrals(in)
	switch {
	case !in.Reached:
		return UnreadVerdict{Deferred: deferred}
	case in.Unread <= 0:
		return UnreadVerdict{Hold: true, Deferred: deferred}
	case in.ShortestRun < bound && deferred < bound-1:
		return UnreadVerdict{Defer: true, Deferred: deferred + 1}
	}
	return UnreadVerdict{Hold: true, AssumedUnchanged: true, Deferred: deferred}
}

func noProgressDecision(in Input) Decision {
	if in.LanesTracked && in.LaneExtensionsOut {
		return Decision{Action: AwaitUser, Reason: LaneExtensionsSpentReason}
	}
	if in.LanesTracked {
		return Decision{Action: AwaitUser, Reason: NoLaneProgressReason}
	}
	return Decision{Action: AwaitUser, Reason: "no Git progress within loop.limits.no_progress_timeout; inspect work and progress tracking before resuming"}
}
