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
}

// SuccessionHold returns the code of the first reason the earlier loop must
// not be continued by a new loop without a person, or "" when there is none.
// It is pure. Every other hold (a pause, a stop, a completion, a person's
// or the session's await-user, a lane's question, nudges spent on a stall
// with no error) is no reason: those are the ordinary states of a loop
// being handed on, and their records stay on the earlier loop.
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
	}
	return ""
}

// SuccessionOverride records that a loop was continued despite a
// SuccessionHold, after a person read it. Only a person may override: a
// caller with no BB identity and no supervisor marker. By is "person".
type SuccessionOverride struct {
	Hold string `json:"hold"`
	By   string `json:"by"`
}
