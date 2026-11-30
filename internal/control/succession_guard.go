package control

// A succession starts a new loop: a new state directory, with its own send
// ledger, no-progress clock, re-prompt and nudge counts, refusal gauge and
// no hold. So continuing a loop that is held because a provider declined
// its work, or because one of its loop-wide limits was reached, would start
// that work again with none of it. AGENTS.md: a refusal, a policy block or
// an account restriction never causes a move, and the loop holds for a
// person. SuccessionHold says which of these the earlier loop is in.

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
	// DeadlineReached, SendLimitReached and NoProgressReached are its
	// loop-wide limits, judged as its own checks judge them.
	DeadlineReached   bool
	SendLimitReached  bool
	NoProgressReached bool
}

// SuccessionHold returns the code of the first reason the earlier loop must
// not be continued by a new loop without a person, or "" when there is none.
// It is pure. Every other hold (a pause, a stop, a completion, a person's
// await-user, a lane's question, a spent per-episode allowance) is no
// reason: those are the ordinary states of a loop being handed on, and
// their records stay on the earlier loop.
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
	case in.DeadlineReached:
		return SuccessionHoldDeadline
	case in.SendLimitReached:
		return SuccessionHoldSendLimit
	case in.NoProgressReached:
		return SuccessionHoldNoProgress
	}
	return ""
}

// SuccessionHoldText says, for a person, what a code means and what to do
// instead. Fixed text only.
func SuccessionHoldText(code string) string {
	switch code {
	case SuccessionHoldUnavailable:
		return "its control, state, send or progress record could not be read, so a refused or restricted turn or a reached limit cannot be ruled out; repair the record on the earlier loop first"
	case SuccessionHoldRestricted:
		return "it is held because the provider denied permission for the request or the account (a restricted turn); fix the access and resume the earlier loop, which gets one more try"
	case SuccessionHoldRefused:
		return "it is held with a question after a long streak of turns the model or provider declined; answer it on the earlier loop (resume it, or pause or stop it)"
	case SuccessionHoldRefusalUnrecovered:
		return "its latest turn was declined by the model or provider and no turn has finished since without a refusal; let the earlier loop continue in its own session, or a person reviews why"
	case SuccessionHoldDeadline:
		return "its loop.limits.deadline has passed; revise the deadline on the earlier loop and resume it"
	case SuccessionHoldSendLimit:
		return "its loop.limits.max_sends attempts are spent; raise the limit on the earlier loop and resume it"
	case SuccessionHoldNoProgress:
		return "its loop.limits.no_progress_timeout passed without Git progress; inspect the work on the earlier loop before resuming it"
	}
	return ""
}

// SuccessionOverride records that a loop was continued despite a
// SuccessionHold, by a caller the hold-clearer rule accepts, after reading
// it. By is "person" (no BB identity) or the BB thread that ran it.
type SuccessionOverride struct {
	Hold string `json:"hold"`
	By   string `json:"by"`
}
