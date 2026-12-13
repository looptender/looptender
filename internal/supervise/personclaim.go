package supervise

import (
	"errors"
	"time"

	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/loopcontext"
)

func PersonClaimOf(stateDir string, now time.Time) decide.PersonClaim {
	r, err := claim.Load(claim.Dir(stateDir), claim.KindSession)
	switch {
	case errors.Is(err, claim.ErrUnsafe):
		return decide.PersonClaimUnsafe
	case err != nil:
		return decide.PersonClaimUnreadable
	case r == nil:
		return decide.PersonClaimNone
	}
	switch r.State(now) {
	case claim.Active:
		return decide.PersonClaimHeld
	case claim.NotInForce:
		return decide.PersonClaimNotInForce
	}
	return decide.PersonClaimNone
}

type personClaimError struct{ claim decide.PersonClaim }

func (e personClaimError) Error() string { return e.reason() }

func (e personClaimError) reason() string {
	if e.claim == decide.PersonClaimHeld {
		return decide.PersonInSessionReason + "; the claim was set while this check ran, before anything was sent"
	}
	d, _ := decide.PersonClaimDecision(e.claim)
	return d.Reason + "; found while this check ran, before anything was sent"
}

func personClaimContext(stateDir string, now time.Time) *loopcontext.PersonClaim {
	pc := PersonClaimOf(stateDir, now)
	switch pc {
	case decide.PersonClaimNone:
		return nil
	case decide.PersonClaimHeld:
		r, _ := claim.Load(claim.Dir(stateDir), claim.KindSession)
		if r == nil {
			return nil
		}
		return &loopcontext.PersonClaim{State: claim.Active, Since: r.Since, Until: r.Until,
			Text: "A person is in this session until " + r.Until.UTC().Format("2006-01-02 15:04 UTC") + "; looptender withholds its wakes until they release it or it expires. This is not a hold."}
	}
	d, _ := decide.PersonClaimDecision(pc)
	return &loopcontext.PersonClaim{State: string(pc), Text: d.Reason}
}
