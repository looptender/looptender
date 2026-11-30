package control

// A succession starts a new loop: a new state directory, with its own send
// ledger, no-progress clock, re-prompt and nudge counts, refusal gauge and
// no hold. So continuing a loop that is held because a provider declined
// its work, because an error or an outcome is still unexplained, or because
// one of its loop-wide limits was reached, would start that work again with
// none of it. AGENTS.md: a refusal, a policy block or an account restriction
// never causes a move, and the loop holds for a person; an unclassified
// error never causes a move; an unknown outcome holds for a person and is
// never retried. SuccessionHold says which of these the earlier loop is in.

// Succession hold codes, in the order they are judged. Each is read from a
// structured record of the earlier loop, never from a note or a transcript.
const (
	// The earlier loop's records could not be read, so none of the below
	// can be ruled out.
	SuccessionHoldUnavailable = "unavailable"
	// An open question of kind restricted, or the restricted-turn marker
	// (state.declineHeldTarget): the provider denied permission for the
	// request or the account.
	SuccessionHoldRestricted = "restricted"
	// An open question of kind refused: a long streak of turns the model or
	// provider declined (BB's policy category among them).
	SuccessionHoldRefused = "refused"
	// A refused turn not yet followed by one that finished without a
	// refusal (state.refusals.streak), held or not.
	SuccessionHoldRefusalUnrecovered = "refusal_unrecovered"
	// A conversation creation or a brief whose outcome is not recorded:
	// state.newThreadIntent, state.childSuccessors.intent or
	// control.briefHold. A thread may exist and be working on the task.
	SuccessionHoldUnknownOutcome = "unknown_outcome"
	// The loop's last observed state is an error (state.lastState). It
	// covers the auth-error hold, the hold after re-prompts were spent on an
	// error of any class, unknown included, and an error still being
	// re-prompted. The class itself is not recorded, so none is excepted.
	SuccessionHoldError = "error"
	// loop.limits.deadline has passed.
	SuccessionHoldDeadline = "deadline"
	// loop.limits.max_sends attempts are spent (sends.json).
	SuccessionHoldSendLimit = "send_limit"
	// loop.limits.no_progress_timeout had passed without Git progress at
	// the loop's latest progress observation (progress.json).
	SuccessionHoldNoProgress = "no_progress"

	// The holds below are judged by who may clear them: a succession must
	// not get rid of a hold the earlier loop's own thread would not be
	// allowed to clear (the hold-clearer rule). The only hold that thread
	// may take back is an await-user it set itself (await-user --withdraw).

	// A BB transfer of the loop is pending (control.pendingTransfer): its
	// outcome is not settled.
	SuccessionHoldPendingTransfer = "pending_transfer"
	// A stop is requested (control.stop); only a resume clears it.
	SuccessionHoldStopped = "stopped"
	// The loop is paused (control.paused); only a resume clears it, and the
	// loop's own thread may not resume.
	SuccessionHoldPaused = "paused"
	// The loop is marked complete (control.completed); only a resume
	// reopens it.
	SuccessionHoldCompleted = "completed"
	// A wait for a condition (wait.json in force): it ends when the
	// supervisor sees the condition, or becomes an ordinary await-user;
	// the thread cannot take it back.
	SuccessionHoldWaiting = "waiting"
	// An await-user the loop's own thread did not set, or set on top of
	// another hold: a person's, another thread's, or one a check raised for
	// a person (a pending interaction or permission prompt, a deferred
	// interaction, target gone, session lost, a stall or idle hold, a spent
	// per-episode allowance).
	SuccessionHoldAwaitingPerson = "awaiting_person"
	// An await-user recorded as the owner thread's own question whose
	// origin the control history cannot confirm (the history was trimmed
	// or cannot be read): refused, as its origin cannot be established.
	SuccessionHoldOriginUnknown = "hold_origin_unknown"
)

// SuccessionGuardInput is what is known about the earlier loop. Every field
// comes from its control record, its state record, its send ledger, its
// progress record or its configuration.
type SuccessionGuardInput struct {
	// Unreadable: control.json, state.json, sends.json or progress.json
	// exists and could not be read.
	Unreadable bool
	// QuestionKind is the kind of its open question, "" for none.
	QuestionKind string
	// DeclineHeld: state.declineHeldTarget is set.
	DeclineHeld bool
	// RefusalStreak is state.refusals.streak.
	RefusalStreak int
	// UnknownOutcome: a creation intent or an unconfirmed brief is on record.
	UnknownOutcome bool
	// LastStateError: state.lastState is "error".
	LastStateError bool
	// DeadlineReached, SendLimitReached and NoProgressReached are its
	// loop-wide limits, judged as its own checks judge them.
	DeadlineReached   bool
	SendLimitReached  bool
	NoProgressReached bool
	// The control flags, from control.json.
	PendingTransfer, Stop, Paused, Completed, AwaitingUser bool
	// Waiting: a wait (looptender wait) is in force.
	Waiting bool
	// OwnQuestion: the await-user is the owner thread's own question, which
	// that thread could withdraw now (own-question.json not withdrawn, the
	// control record unchanged since, the history's last control change
	// that await-user by the owner thread), and withdrawing it would leave
	// no other hold.
	OwnQuestion bool
	// OwnQuestionUnconfirmed: own-question.json says so and the control
	// record is unchanged since, but the history cannot confirm it.
	OwnQuestionUnconfirmed bool
}

// SuccessionHold returns the code of the first reason the earlier loop must
// not be continued by a new loop without a person, or "" when there is none.
// It is pure. No hold is no reason (the loop is still supervising; the
// archive waits until it is held). The await-user the owner thread set
// itself, with nothing under it, is no reason: that thread could take it
// back, and it is the ordinary state of a coordinator that handed off.
// Disabled, superseded and archived are no reason by themselves: enable
// is open to the owner thread, and the other two are declarations by the
// owner or a person; the holds under them are judged as above.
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
		return "" // the thread's own question: it could take it back itself
	case in.AwaitingUser && in.OwnQuestionUnconfirmed:
		return SuccessionHoldOriginUnknown
	case in.AwaitingUser:
		return SuccessionHoldAwaitingPerson
	}
	return ""
}

// SuccessionHoldText says, for a person, what a code means. Fixed text.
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

// SuccessionHoldRemedy says what a person does on the earlier loop instead.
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

// acceptPredecessorHoldFlagText is the override flag, as remedies name it.
const acceptPredecessorHoldFlagText = "--accept-predecessor-hold"

// SuccessionOverride records that a loop was continued despite a
// SuccessionHold, after a person read it. Only a person may override: a
// caller with no BB identity and no supervisor marker. By is "person".
type SuccessionOverride struct {
	Hold string `json:"hold"`
	By   string `json:"by"`
}
