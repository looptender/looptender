package supervise

import (
	"errors"

	"github.com/looptender/looptender/internal/adapter"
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
		in.Window = &decide.SendWindowFacts{Generation: w.Generation, Target: w.Target, BaseSeq: w.BaseSeq, Own: w.Own, Unmatched: w.Unmatched, Synced: w.Seq == l.Seq}
	}
	if o := ctl.Ownership; o != nil {
		in.OwnerKnown, in.Generation = true, o.Generation
		in.OwnerFollowed = o.Previous != nil && o.Previous.Status == control.StatusSupervisorHandoff
	}
	if c := obs.Turns; c != nil {
		in.PersonKnown, in.PersonSeqs, in.LogSeq = true, c.PersonSeqs, c.LogSeq
	}
	d := decide.DecideSendWindow(in)
	if d.Action != decide.SendWindowKeep && !t.opts.DryRun {
		base := state.SendWindowBase{Generation: in.Generation, Target: target, LogSeq: in.LogSeq}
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

func (t *tick) settleOwnSend(a adapter.Adapter, target string, err error) {
	if t.loop.Limits.MaxSends <= 0 || t.opts.DryRun {
		return
	}
	var seq int64
	if s, ok := a.(adapter.SentSequencer); ok && err == nil {
		seq, _ = s.SentSequence()
	}
	var refused adapter.ErrNotStarted
	if state.SettleOwnSend(t.loop.StateDir, target, seq, !errors.As(err, &refused)) != nil {
		t.warn("the send allowance window could not record this send's sequence; it stays counted as unmatched")
	}
}
