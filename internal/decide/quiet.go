package decide

import "time"

type QuietKind int

const (
	QuietFinished QuietKind = iota
	QuietExplained
	QuietTrouble
)

type QuietCause string

const (
	QuietUnread        QuietCause = "agent_unread"
	QuietNotReached    QuietCause = "agent_not_reached"
	QuietPending       QuietCause = "agent_pending"
	QuietStopping      QuietCause = "agent_stopping"
	QuietQueued        QuietCause = "message_queued"
	QuietProviderRetry QuietCause = "provider_retry"
	QuietUnverified    QuietCause = "state_unverified"
	QuietSilentTurn    QuietCause = "silent_turn"
	QuietLimit         QuietCause = "usage_limit"
	QuietNetwork       QuietCause = "network"
	QuietOverloaded    QuietCause = "provider_overloaded"
	QuietRefused       QuietCause = "refused"
	QuietError         QuietCause = "error"
)

type QuietInput struct {
	Held          bool
	OutsideWindow bool
	Yielded       bool
	Reported      bool
	ReadFailed    bool
	ObservedOnly  bool
	ObsKnown      bool
	Obs           Observation
	HungTurn      bool
	LimitTold     bool
	NetworkTold   bool
	Troubled      time.Duration
	LimitPatience time.Duration
	SilentAfter   time.Duration
	Since         time.Time
	Now           time.Time
}

type QuietVerdict struct {
	Kind    QuietKind
	Cause   QuietCause
	Overdue bool
}

func Quiet(in QuietInput) QuietVerdict {
	finished, explained := QuietVerdict{Kind: QuietFinished}, QuietVerdict{Kind: QuietExplained}
	trouble := func(c QuietCause) QuietVerdict { return QuietVerdict{Kind: QuietTrouble, Cause: c} }
	o := in.Obs
	switch {
	case in.Held || in.OutsideWindow:
		return finished
	case in.Yielded || in.Reported:
		return explained
	case in.ReadFailed:
		return trouble(QuietUnread)
	case !in.ObsKnown:
		return trouble(QuietNotReached)
	case o.AwaitingInput || o.DeferredInteraction || len(o.AwaitingChildren) > 0:
		return finished
	case !in.Since.IsZero() && o.TurnCompletedAt.After(in.Since) && o.State != Error:
		return finished
	}
	switch o.State {
	case Unknown:
		if in.ObservedOnly {
			return explained
		}
		return trouble(QuietUnread)
	case Pending:
		return trouble(QuietPending)
	case Stopping:
		return trouble(QuietStopping)
	case Active:
		return quietActive(in, explained, trouble)
	case Idle:
		switch {
		case o.IdleUsageLimit:
			return quietLimit(in, explained, trouble)
		case o.ActiveChildren > 0 || o.Background > 0:
			return explained
		case o.Queued > 0:
			return trouble(QuietQueued)
		case o.RetryUnverified || o.ChildrenUnverified:
			return trouble(QuietUnverified)
		}
		return finished
	case Error:
		if o.ErrorClass == ErrRateLimit {
			return quietLimit(in, explained, trouble)
		}
		if in.NetworkTold {
			return explained
		}
		switch o.ErrorClass {
		case ErrNetwork:
			return trouble(QuietNetwork)
		case ErrOverloaded:
			return trouble(QuietOverloaded)
		case ErrRefused:
			return trouble(QuietRefused)
		}
		switch {
		case o.Queued > 0:
			return trouble(QuietQueued)
		case o.Retrying:
			return trouble(QuietProviderRetry)
		}
		return trouble(QuietError)
	}
	return trouble(QuietUnread)
}

func quietActive(in QuietInput, explained QuietVerdict, trouble func(QuietCause) QuietVerdict) QuietVerdict {
	o := in.Obs
	switch {
	case o.ActiveChildren > 0:
		return explained
	case in.HungTurn:
		return trouble(QuietSilentTurn)
	case o.Retrying:
		return trouble(QuietProviderRetry)
	case o.TurnUnknown || o.RetryUnverified:
		return trouble(QuietUnverified)
	case o.Turn != nil && !o.Turn.ToolsRunning && !o.Turn.LastActivityAt.IsZero() && in.Now.Sub(o.Turn.LastActivityAt) >= in.SilentAfter:
		return trouble(QuietSilentTurn)
	}
	return explained
}

func quietLimit(in QuietInput, explained QuietVerdict, trouble func(QuietCause) QuietVerdict) QuietVerdict {
	ahead := in.Obs.ResetsAt.After(in.Now)
	if in.LimitTold || ahead && in.Troubled < in.LimitPatience {
		explained.Cause = QuietLimit
		return explained
	}
	v := trouble(QuietLimit)
	v.Overdue = ahead
	return v
}
