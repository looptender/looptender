package decide

import "time"

func QueuedRetryInTheWay(in Input) bool {
	o, f := in.Obs, in.Failover
	return o.State == Error && o.ErrorClass == ErrRateLimit && o.Queued > 0 &&
		f.Eligible && f.Available && !in.HandoffDeferred && in.RefusalStreak == 0 &&
		(f.ResetIn <= 0 || f.ResetIn > f.WaitIfResetWithin)
}

func RetryFarEnough(f Failover, retryIn time.Duration) bool {
	return f.ResetIn > f.WaitIfResetWithin || f.ResetIn <= 0 && retryIn > f.WaitIfResetWithin
}

func LaneRetryInTheWay(f LaneFacts, onlyOwnRetry bool, resetIn, retryIn, waitIfResetWithin time.Duration) bool {
	return f.Verified && f.InputKnown && !f.WaitingOnPerson && f.ClassKnown && f.Class == ErrRateLimit &&
		f.Queued == 1 && onlyOwnRetry &&
		RetryFarEnough(Failover{ResetIn: resetIn, WaitIfResetWithin: waitIfResetWithin}, retryIn)
}

type RetryRelease string

const (
	RetryReleased       RetryRelease = "released"
	RetryMessageWaiting RetryRelease = "message_waiting"
	RetryTurnRunning    RetryRelease = "turn_running"
	RetryUnconfirmed    RetryRelease = "unconfirmed"
	RetryNotCancelled   RetryRelease = "not_cancelled"
)

func RetryReleasedNow(after ThreadOptions) RetryRelease {
	switch {
	case !after.Read:
		return RetryUnconfirmed
	case after.State != Error && after.State != Idle:
		return RetryTurnRunning
	case after.Queued > 0:
		return RetryMessageWaiting
	}
	return RetryReleased
}
