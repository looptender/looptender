package control

import "testing"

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
		// Holds and states that are not a reason: they reach the guard as
		// nothing at all, since none of its inputs is set.
		{"running, no hold", SuccessionGuardInput{}, ""},
		{"paused", SuccessionGuardInput{}, ""},
		{"stop requested", SuccessionGuardInput{}, ""},
		{"disabled", SuccessionGuardInput{}, ""},
		{"completed", SuccessionGuardInput{}, ""},
		{"await-user by a person or the session", SuccessionGuardInput{}, ""},
		{"await-user for a lane's question", SuccessionGuardInput{}, ""},
		{"per-episode allowance spent (episodeHold)", SuccessionGuardInput{}, ""},
		{"nudges spent on a stall with no error", SuccessionGuardInput{}, ""},
		{"target gone or session lost", SuccessionGuardInput{}, ""},
		{"an unknown question kind", SuccessionGuardInput{QuestionKind: "example-future-kind"}, ""},
		{"a refusal streak that recovered", SuccessionGuardInput{RefusalStreak: 0}, ""},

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
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SuccessionHold(tc.in)
			if got != tc.want {
				t.Fatalf("SuccessionHold(%+v) = %q, want %q", tc.in, got, tc.want)
			}
			if got != "" && (SuccessionHoldText(got) == "" || SuccessionHoldRemedy(got) == "") {
				t.Fatalf("no text for %q", got)
			}
		})
	}
}
