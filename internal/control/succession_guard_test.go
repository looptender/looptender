package control

import (
	"strings"
	"testing"
)

// Every hold kind and recorded cause a loop can be in, and whether a new
// loop may continue it without a person. The ordinary holds of a loop being
// handed on are no reason; a refused, restricted or policy-blocked turn and
// a reached loop-wide limit are, and the first reason found wins.
func TestSuccessionHoldTable(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   SuccessionGuardInput
		want string
	}{
		// Not a reason: no hold, or only holds the earlier loop's own thread
		// could clear.
		{"running, no hold (the archive waits for a hold)", SuccessionGuardInput{}, ""},
		{"disabled only (enable is open to the owner thread)", SuccessionGuardInput{}, ""},
		{"own await-user the owner thread could withdraw", SuccessionGuardInput{AwaitingUser: true, OwnQuestion: true}, ""},
		{"nudges spent on a stall with no error, not held", SuccessionGuardInput{}, ""},
		{"an unknown question kind, not held", SuccessionGuardInput{QuestionKind: "example-future-kind"}, ""},
		{"a refusal streak that recovered", SuccessionGuardInput{RefusalStreak: 0}, ""},

		// Holds the earlier loop's own thread could not clear.
		{"pending transfer", SuccessionGuardInput{PendingTransfer: true}, SuccessionHoldPendingTransfer},
		{"stop requested", SuccessionGuardInput{Stop: true}, SuccessionHoldStopped},
		{"paused", SuccessionGuardInput{Paused: true}, SuccessionHoldPaused},
		{"completed", SuccessionGuardInput{Completed: true}, SuccessionHoldCompleted},
		{"a wait in force", SuccessionGuardInput{AwaitingUser: true, Waiting: true}, SuccessionHoldWaiting},
		{"await-user by a person, another thread or a check", SuccessionGuardInput{AwaitingUser: true}, SuccessionHoldAwaitingPerson},
		{"own await-user whose origin cannot be confirmed", SuccessionGuardInput{AwaitingUser: true, OwnQuestionUnconfirmed: true}, SuccessionHoldOriginUnknown},
		{"own await-user on top of a pause", SuccessionGuardInput{AwaitingUser: true, Paused: true}, SuccessionHoldPaused},
		// An own await-user set on top of another await-user: withdrawing it
		// would leave the one underneath, which the thread could not clear,
		// so it is not an own question the guard lets through.
		{"own await-user on top of another await-user", SuccessionGuardInput{AwaitingUser: true, OwnQuestion: false}, SuccessionHoldAwaitingPerson},
		{"an unknown question kind while awaiting", SuccessionGuardInput{QuestionKind: "example-future-kind", AwaitingUser: true}, SuccessionHoldAwaitingPerson},

		// Reasons.
		{"records unreadable", SuccessionGuardInput{Unreadable: true}, SuccessionHoldUnavailable},
		{"restricted question", SuccessionGuardInput{QuestionKind: QuestionRestricted}, SuccessionHoldRestricted},
		{"restricted marker without its question", SuccessionGuardInput{DeclineHeld: true}, SuccessionHoldRestricted},
		{"refused question (long streak; BB policy category among them)", SuccessionGuardInput{QuestionKind: QuestionRefused, RefusalStreak: 10}, SuccessionHoldRefused},
		{"refused turn still unrecovered, not held", SuccessionGuardInput{RefusalStreak: 1}, SuccessionHoldRefusalUnrecovered},
		{"unknown outcome: unconfirmed brief or creation intent", SuccessionGuardInput{UnknownOutcome: true}, SuccessionHoldUnknownOutcome},
		{"last state error: auth, re-prompts spent, unknown class", SuccessionGuardInput{LastStateError: true}, SuccessionHoldError},
		{"deadline passed", SuccessionGuardInput{DeadlineReached: true}, SuccessionHoldDeadline},
		{"send limit spent", SuccessionGuardInput{SendLimitReached: true}, SuccessionHoldSendLimit},
		{"no progress within the timeout", SuccessionGuardInput{NoProgressReached: true}, SuccessionHoldNoProgress},

		// Order: unreadable, then restriction over refusal, then limits.
		{"unreadable wins", SuccessionGuardInput{Unreadable: true, QuestionKind: QuestionRestricted, DeadlineReached: true}, SuccessionHoldUnavailable},
		{"restriction over refusal", SuccessionGuardInput{QuestionKind: QuestionRefused, DeclineHeld: true, RefusalStreak: 3}, SuccessionHoldRestricted},
		{"refusal over a limit", SuccessionGuardInput{RefusalStreak: 2, SendLimitReached: true}, SuccessionHoldRefusalUnrecovered},
		{"refusal over an unknown outcome", SuccessionGuardInput{RefusalStreak: 1, UnknownOutcome: true}, SuccessionHoldRefusalUnrecovered},
		{"unknown outcome over an error", SuccessionGuardInput{UnknownOutcome: true, LastStateError: true}, SuccessionHoldUnknownOutcome},
		{"error over a limit", SuccessionGuardInput{LastStateError: true, DeadlineReached: true}, SuccessionHoldError},
		{"deadline over send limit over progress", SuccessionGuardInput{DeadlineReached: true, SendLimitReached: true, NoProgressReached: true}, SuccessionHoldDeadline},
		{"send limit over progress", SuccessionGuardInput{SendLimitReached: true, NoProgressReached: true}, SuccessionHoldSendLimit},
		{"limits over a pause", SuccessionGuardInput{NoProgressReached: true, Paused: true}, SuccessionHoldNoProgress},
		{"stop over pause", SuccessionGuardInput{Stop: true, Paused: true}, SuccessionHoldStopped},
		{"a wait over an own question", SuccessionGuardInput{AwaitingUser: true, Waiting: true, OwnQuestion: true}, SuccessionHoldWaiting},
		{"a restriction over an own question", SuccessionGuardInput{AwaitingUser: true, OwnQuestion: true, QuestionKind: QuestionRestricted}, SuccessionHoldRestricted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SuccessionHold(tc.in)
			if got != tc.want {
				t.Fatalf("SuccessionHold(%+v) = %q, want %q", tc.in, got, tc.want)
			}
			if got != "" && (SuccessionHoldText(got) == "" || SuccessionHoldRemedy(got) == "") {
				t.Fatalf("no text for %q", got)
			}
			if got == SuccessionHoldPaused && !strings.Contains(SuccessionHoldRemedy(got), "paused it in order to hand it on continues it here with --accept-predecessor-hold") {
				t.Fatalf("no text for %q", got)
			}
		})
	}
}
