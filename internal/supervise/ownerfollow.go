package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) ownerOf() (string, uint64) {
	f, err := control.Load(t.loop.StateDir)
	if err != nil || f.Ownership == nil || control.CheckOwner(f, "", false) != nil || control.CheckTransferReady(f) != nil {
		return "", 0
	}
	return f.Ownership.ThreadID, f.Ownership.Generation
}

func (t *tick) ownerWillFollow(thread string) bool {
	owner, _ := t.ownerOf()
	return thread != "" && owner == thread
}

func (t *tick) followOwner(from, to, reason string) {
	if t.opts.DryRun || from == "" || to == "" || from == to {
		return
	}
	if m := t.st.PendingOwnerMove; m != nil && m.To == from {
		if owner, generation := t.ownerOf(); owner == m.From && generation == m.FromGeneration {
			if to == m.From {
				t.st.PendingOwnerMove = nil
				t.saveOwnerMove()
				return
			}
			t.st.PendingOwnerMove = &state.OwnerMove{From: m.From, FromGeneration: m.FromGeneration, To: to, Reason: reason, At: t.now}
			t.saveOwnerMove()
			t.afterSave = append(t.afterSave, t.applyOwnerMove)
			return
		}
	}
	t.dropOwnerMove("the loop moved again before it was applied")
	owner, generation := t.ownerOf()
	if owner != from {
		return
	}
	t.st.PendingOwnerMove = &state.OwnerMove{From: from, FromGeneration: generation, To: to, Reason: reason, At: t.now}
	t.afterSave = append(t.afterSave, t.applyOwnerMove)
}

func (t *tick) applyOwnerMove() {
	m := t.st.PendingOwnerMove
	if m == nil || t.opts.DryRun {
		return
	}
	if t.activeThread() != m.To {
		t.dropOwnerMove("the active target is no longer the thread it was for")
		return
	}
	var r incident.Record
	moved := false
	_, err := control.UpdateChecked(t.loop.StateDir, func(f *control.File) error {
		r = incident.Record{Kind: "control", CheckStartedAt: t.now, Build: t.opts.Version,
			ControlBefore: incident.Gate(f.Gate()), ControlChange: &incident.ControlChange{Operation: "supervisor_handoff", Caller: "unavailable", OwnerPresentBefore: f.Ownership != nil}}
		var err error
		moved, err = control.FollowHandoff(f, m.From, m.FromGeneration, m.To, m.At)
		r.ControlAfter = incident.Gate(f.Gate())
		r.ControlChange.OwnerPresentAfter = f.Ownership != nil
		r.ControlChange.OwnershipChanged = moved
		return err
	})
	if err != nil {
		t.warn("loop ownership could not follow the move to %s yet; the earlier owner keeps it and the next check tries again: %v", m.To, err)
		return
	}
	if moved {
		r.ControlChange.SaveObservedAt = time.Now().UTC()
		_ = incident.Append(t.loop.StateDir, r)
		t.res.OwnerMovedTo = m.To
	} else if owner, _ := t.ownerOf(); owner != m.To {
		t.warn("loop ownership did not follow the move to %s: the owner changed explicitly in the meantime, and that change stands", m.To)
	}
	t.st.PendingOwnerMove = nil
	if saved, err := state.Load(t.loop.StateDir); err == nil {
		saved.PendingOwnerMove = nil
		_ = state.Save(t.loop.StateDir, saved)
	}
}

func (t *tick) saveOwnerMove() {
	if saved, err := state.Load(t.loop.StateDir); err == nil {
		saved.PendingOwnerMove = t.st.PendingOwnerMove
		_ = state.Save(t.loop.StateDir, saved)
	}
}

func (t *tick) dropOwnerMove(why string) {
	if t.st.PendingOwnerMove == nil {
		return
	}
	t.warn("a pending move of loop ownership was dropped: %s; the owner is unchanged", why)
	t.st.PendingOwnerMove = nil
	if saved, err := state.Load(t.loop.StateDir); err == nil && saved.PendingOwnerMove != nil {
		saved.PendingOwnerMove = nil
		_ = state.Save(t.loop.StateDir, saved)
	}
}

func (t *tick) activeThread() string {
	target := t.st.Target()
	agent := t.loop.Agent
	if target != state.Primary {
		if t.fb == nil {
			return ""
		}
		c, ok := t.fb.Find(target)
		if !ok || c.Disabled {
			return ""
		}
		if agent, ok = t.st.CandidateAgent(c); !ok {
			return ""
		}
	}
	if agent.Adapter != "bb" || agent.BB == nil {
		return ""
	}
	return agent.BB.Thread
}

func (t *tick) completeOwnerMove() {
	if t.st.PendingOwnerMove != nil {
		t.applyOwnerMove()
	}
}
