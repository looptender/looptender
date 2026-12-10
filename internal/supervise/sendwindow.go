package supervise

import (
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) sendWindowInput(obs decide.Observation, ctl control.File, target string, idle decide.IdleSpacing) (near, unchanged bool) {
	limit := t.loop.Limits.MaxSends
	if limit <= 0 {
		return false, false
	}
	l, err := state.LoadLedger(t.loop.StateDir)
	if err != nil {
		return false, false
	}
	used := *l.Used
	unchanged = obs.Turns != nil && (idle.Unchanged > 0 || (idle.Max <= 0 && t.idleRepeatUnchanged))
	w, err := state.LoadSendWindow(t.loop.StateDir)
	if err != nil {
		return decide.SendsNearCap(limit, used), unchanged
	}
	in := decide.SendWindowInput{Max: limit, Used: used, Target: target}
	if w != nil {
		in.Window = &decide.SendWindowFacts{Generation: w.Generation, Target: w.Target, PersonBase: w.PersonBase, Told: w.Told, Synced: w.Seq == l.Seq}
	}
	if o := ctl.Ownership; o != nil {
		in.OwnerKnown, in.Generation = true, o.Generation
		in.OwnerFollowed = o.Previous != nil && o.Previous.Status == control.StatusSupervisorHandoff
	}
	if c := obs.Turns; c != nil {
		in.PersonKnown, in.PersonRequests = true, c.Person
	}
	d := decide.DecideSendWindow(in)
	if d.Action != decide.SendWindowKeep && !t.opts.DryRun {
		base := state.SendWindowBase{Generation: in.Generation, Target: target, PersonRequests: in.PersonRequests}
		if d.Action == decide.SendWindowRenew {
			if err := state.RenewSendWindow(t.loop.StateDir, d.Cause, t.now, base); err != nil {
				t.warn("the send allowance could not be renewed: %v", err)
			} else {
				used = 0
				if state.Append(t.loop.StateDir, state.Event{At: t.now, Loop: t.loop.Name, Event: "send_allowance", Action: "renew", Reason: d.Cause, Target: target}) != nil {
					t.warn("the renewal of the send allowance could not be added to the run history")
				}
			}
		} else if err := state.RebaseSendWindow(t.loop.StateDir, base); err != nil {
			t.warn("the send allowance window could not be saved: %v", err)
		}
	}
	return decide.SendsNearCap(limit, used), unchanged
}
