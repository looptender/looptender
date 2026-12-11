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
	Bound         int
	RecordUnknown bool
}

type UnreadVerdict struct {
	Hold             bool
	Defer            bool
	AssumedUnchanged bool
}

func UnreadHold(in UnreadInput) UnreadVerdict {
	if !in.Reached {
		return UnreadVerdict{}
	}
	if in.Unread <= 0 {
		return UnreadVerdict{Hold: true}
	}
	bound := in.Bound
	if bound <= 0 {
		bound = DefaultUnreadChecks
	}
	if !in.RecordUnknown && in.ShortestRun < bound && in.Deferred < bound-1 {
		return UnreadVerdict{Defer: true}
	}
	return UnreadVerdict{Hold: true, AssumedUnchanged: true}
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
