package decide

import "testing"

func TestASignInHoldsForAPersonAndNeverMoves(t *testing.T) {
	for _, tc := range []struct {
		name     string
		signInTo string
		want     Action
		reason   string
	}{
		{"the provider needs a person to sign in", "Grok Build", AwaitUser, SignInReason("Grok Build")},
		{"another auth error listed in failover_on", "", Handoff, "error: auth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			in.Obs.State, in.Obs.ErrorClass, in.Obs.SignInTo = Error, ErrAuth, tc.signInTo
			in.Failover = Failover{Eligible: true, Available: true}
			if got := Decide(in); got.Action != tc.want || got.Reason != tc.reason {
				t.Fatalf("got %s %q, want %s %q", got.Action, got.Reason, tc.want, tc.reason)
			}
		})
	}
}

func TestSignInResumeStaysOnTheSameRoute(t *testing.T) {
	in := base()
	in.Obs.State, in.Obs.ErrorClass, in.Obs.SignInTo = Error, ErrAuth, "Grok Build"
	in.Failover = Failover{Eligible: true, Available: true}
	in.SignInAcknowledged = true
	if got := Decide(in); got.Action != Reprompt {
		t.Fatalf("got %s %q", got.Action, got.Reason)
	}
}
