package control

const (
	SuccessionHoldUnavailable        = "unavailable"
	SuccessionHoldRestricted         = "restricted"
	SuccessionHoldRefused            = "refused"
	SuccessionHoldRefusalUnrecovered = "refusal_unrecovered"
	SuccessionHoldUnknownOutcome     = "unknown_outcome"
	SuccessionHoldError              = "error"
	SuccessionHoldDeadline           = "deadline"
	SuccessionHoldSendLimit          = "send_limit"
	SuccessionHoldNoProgress         = "no_progress"

	SuccessionHoldPendingTransfer = "pending_transfer"
	SuccessionHoldStopped         = "stopped"
	SuccessionHoldPaused          = "paused"
	SuccessionHoldCompleted       = "completed"
	SuccessionHoldWaiting         = "waiting"
	SuccessionHoldAwaitingPerson  = "awaiting_person"
	SuccessionHoldOriginUnknown   = "hold_origin_unknown"
)

type SuccessionGuardInput struct {
	Unreadable                                             bool
	QuestionKind                                           string
	DeclineHeld                                            bool
	RefusalStreak                                          int
	UnknownOutcome                                         bool
	LastStateError                                         bool
	DeadlineReached                                        bool
	SendLimitReached                                       bool
	NoProgressReached                                      bool
	PendingTransfer, Stop, Paused, Completed, AwaitingUser bool
	Waiting                                                bool
	OwnQuestion                                            bool
	OwnQuestionUnconfirmed                                 bool
}

func SuccessionHold(in SuccessionGuardInput) string {
	switch {
	case in.Unreadable:
		return SuccessionHoldUnavailable
	case in.QuestionKind == QuestionRestricted || in.DeclineHeld:
		return SuccessionHoldRestricted
	case in.QuestionKind == QuestionRefused:
		return SuccessionHoldRefused
	case in.RefusalStreak > 0:
		return SuccessionHoldRefusalUnrecovered
	case in.UnknownOutcome:
		return SuccessionHoldUnknownOutcome
	case in.LastStateError:
		return SuccessionHoldError
	case in.DeadlineReached:
		return SuccessionHoldDeadline
	case in.SendLimitReached:
		return SuccessionHoldSendLimit
	case in.NoProgressReached:
		return SuccessionHoldNoProgress
	case in.PendingTransfer:
		return SuccessionHoldPendingTransfer
	case in.Stop:
		return SuccessionHoldStopped
	case in.Paused:
		return SuccessionHoldPaused
	case in.Completed:
		return SuccessionHoldCompleted
	case in.AwaitingUser && in.Waiting:
		return SuccessionHoldWaiting
	case in.AwaitingUser && in.OwnQuestion:
		return ""
	case in.AwaitingUser && in.OwnQuestionUnconfirmed:
		return SuccessionHoldOriginUnknown
	case in.AwaitingUser:
		return SuccessionHoldAwaitingPerson
	}
	return ""
}

func SuccessionHoldText(code string) string {
	switch code {
	case SuccessionHoldUnavailable:
		return "its control, state, send or progress record could not be read, so a refused or restricted turn, an unexplained error or a reached limit cannot be ruled out"
	case SuccessionHoldRestricted:
		return "it is held because the provider denied permission for the request or the account (a restricted turn)"
	case SuccessionHoldRefused:
		return "it is held with a question after a long streak of turns the model or provider declined"
	case SuccessionHoldRefusalUnrecovered:
		return "its latest turn was declined by the model or provider and no turn has finished since without a refusal"
	case SuccessionHoldUnknownOutcome:
		return "a conversation it was creating, or a brief it was sending, has an outcome that is not recorded, so another thread may already be working on the task"
	case SuccessionHoldError:
		return "its last observed state is an error (an auth error, an error that outlasted its re-prompts, or one of an unknown class)"
	case SuccessionHoldDeadline:
		return "its loop.limits.deadline has passed"
	case SuccessionHoldSendLimit:
		return "its loop.limits.max_sends attempts are spent"
	case SuccessionHoldNoProgress:
		return "its loop.limits.no_progress_timeout passed without Git progress"
	case SuccessionHoldPendingTransfer:
		return "a transfer of it is pending"
	case SuccessionHoldStopped:
		return "a stop is requested on it, which only a person's resume clears"
	case SuccessionHoldPaused:
		return "it is paused, which only a person's resume clears"
	case SuccessionHoldCompleted:
		return "it is marked complete, which only a person's resume reopens"
	case SuccessionHoldWaiting:
		return "it is waiting for a condition the supervisor checks, which its thread cannot take back"
	case SuccessionHoldAwaitingPerson:
		return "it is waiting for a person: an await-user its own thread did not set, or one it set on top of another hold (another await-user, a pause) that it could not clear"
	case SuccessionHoldOriginUnknown:
		return "it is waiting for a person, and its control history cannot confirm that its own thread set that hold"
	}
	return ""
}

func SuccessionHoldRemedy(code string) string {
	switch code {
	case SuccessionHoldUnavailable:
		return "repair the record on the earlier loop first"
	case SuccessionHoldRestricted:
		return "fix the access and resume the earlier loop, which gets one more try"
	case SuccessionHoldRefused:
		return "answer its question on the earlier loop (resume it, or pause or stop it)"
	case SuccessionHoldRefusalUnrecovered:
		return "let the earlier loop continue in its own session, or review why it is declined"
	case SuccessionHoldUnknownOutcome:
		return "settle it on the earlier loop: find the thread in BB, then resume (it looks again) or retarget"
	case SuccessionHoldError:
		return "fix the cause and resume the earlier loop"
	case SuccessionHoldDeadline:
		return "revise the deadline on the earlier loop and resume it"
	case SuccessionHoldSendLimit:
		return "raise the limit on the earlier loop and resume it"
	case SuccessionHoldNoProgress:
		return "inspect the work on the earlier loop before resuming it"
	case SuccessionHoldPendingTransfer:
		return "finish or recover the transfer on the earlier loop first"
	case SuccessionHoldPaused:
		return "a person who paused it in order to hand it on continues it here with " + acceptPredecessorHoldFlagText + " from an ordinary terminal outside BB; otherwise they review the earlier loop and resume it (a coordinator handing off holds itself with await-user from its own thread instead)"
	case SuccessionHoldStopped, SuccessionHoldCompleted, SuccessionHoldAwaitingPerson, SuccessionHoldOriginUnknown:
		return "a person reviews the earlier loop and resumes it, or decides to continue it here"
	case SuccessionHoldWaiting:
		return "let the wait end on the earlier loop, or a person resumes it"
	}
	return ""
}

const acceptPredecessorHoldFlagText = "--accept-predecessor-hold"

type SuccessionOverride struct {
	Hold string `json:"hold"`
	By   string `json:"by"`
}
