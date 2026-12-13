package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/loopcontext"
)

func PersonClaimOf(stateDir string, now time.Time) decide.PersonClaim {
	r, err := claim.Load(claim.Dir(stateDir), claim.KindSession)
	switch {
	case err != nil:
		return decide.PersonClaimUnreadable
	case r != nil && r.State(now) == claim.Active:
		return decide.PersonClaimHeld
	}
	return decide.PersonClaimNone
}

func personClaimContext(stateDir string, now time.Time) *loopcontext.PersonClaim {
	r, err := claim.Load(claim.Dir(stateDir), claim.KindSession)
	switch {
	case err != nil:
		return &loopcontext.PersonClaim{State: "unreadable", Text: decide.PersonClaimUnreadableReason}
	case r == nil || r.State(now) != claim.Active:
		return nil
	}
	return &loopcontext.PersonClaim{State: claim.Active, Since: r.Since, Until: r.Until,
		Text: "A person is in this session until " + r.Until.UTC().Format("2006-01-02 15:04 UTC") + "; looptender withholds its wakes until they release it or it expires. This is not a hold."}
}
