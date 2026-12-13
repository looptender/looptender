package supervise

import (
	"errors"
	"fmt"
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

func (t *tick) noticeLongClaim() {
	if t.opts.DryRun {
		return
	}
	var noticed *claim.Record
	_, err := claim.Update(claim.Dir(t.loop.StateDir), claim.KindSession, func(cur *claim.Record, unreadable bool) (claim.Change, error) {
		if unreadable || cur == nil || cur.State(t.now) != claim.Active || !cur.LongNotice.IsZero() || t.now.Sub(cur.Since) <= claim.MaxFor {
			return claim.Change{}, nil
		}
		next := *cur
		next.LongNotice = t.now.UTC()
		noticed = &next
		return claim.Change{Next: &next}, nil
	})
	if err != nil {
		t.warn("whether the person's claim has stood more than %s could not be checked: %v", claim.MaxFor, err)
		return
	}
	if noticed == nil {
		return
	}
	t.report("await_user", fmt.Sprintf("%s: a person's claim on this session has stood since %s, more than %s through extensions; wakes, nudges and replies stay withheld until it is released (looptender claim session --release) or it ends at %s", t.loop.Name, noticed.Since.UTC().Format(time.RFC3339), claim.MaxFor, noticed.Until.UTC().Format(time.RFC3339)), map[string]any{"personClaim": "long", "since": noticed.Since.UTC(), "until": noticed.Until.UTC()})
}
