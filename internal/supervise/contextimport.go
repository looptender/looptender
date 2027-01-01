package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) withContextImportLine(m prompt.Message, a adapter.Adapter) prompt.Message {
	if t.opts.DryRun {
		return m
	}
	carries := !m.NoticeOnly && m.GoalForm != prompt.GoalShort
	r, err := control.LoadContextImport(t.loop.StateDir)
	if err != nil || r == nil || !((r.State == control.ContextImportRequested && carries) || (r.State == control.ContextImportDelivered && r.WokenAt == nil)) {
		return m
	}
	held, lerr := lock.AcquireNamed(t.loop.StateDir, lock.Control)
	if lerr != nil {
		if r.State == control.ContextImportRequested {
			t.warn("the context import line was not carried on this wake: the control record is being changed; the next full wake tries again")
		}
		return m
	}
	defer held.Release()
	r, err = control.LoadContextImport(t.loop.StateDir)
	if err != nil || r == nil {
		return m
	}
	now := t.now.UTC()
	if r.State == control.ContextImportDelivered {
		if r.WokenAt == nil && r.DeliveredAt != nil && now.After(*r.DeliveredAt) {
			r.WokenAt = &now
			if serr := control.SaveContextImport(t.loop.StateDir, *r); serr != nil {
				t.warn("the context import record could not be updated: %v", serr)
			}
		}
		return m
	}
	if r.State != control.ContextImportRequested || !carries {
		return m
	}
	target := t.res.Target
	conversation, _ := conversationKey(a)
	raw, cannotSay := "", false
	if k, ok := a.(adapter.ConversationKeyer); ok {
		key, known := k.ConversationKey()
		if known {
			raw = key
		}
		cannotSay = !known
	}
	if raw == "" && target == state.Primary && t.loop.BB != nil && t.loop.BB.Thread != "" {
		raw = t.loop.BB.Thread
		conversation = prompt.ConversationHash(raw)
		cannotSay = false
	}
	if cannotSay && r.Target == target && r.Conversation != "" {
		t.warn("the context import line was not carried on this wake: the target cannot say which conversation it is on; the next full wake tries again")
		return m
	}
	if r.Target == "" || r.Target != target || (r.Conversation != "" && conversation != r.Conversation) {
		r.State, r.NotSentAt, r.NotSentReason = control.ContextImportNotSent, &now, control.ContextImportConversationChanged
		if serr := control.SaveContextImport(t.loop.StateDir, *r); serr != nil {
			t.warn("the context import record could not be updated: %v", serr)
		}
		t.warn("the context import request was not sent: the loop is no longer on the conversation it was asked for; ask again from that conversation if it is still wanted")
		return m
	}
	_, agent := t.resolve(target)
	r.State, r.DeliveredAt = control.ContextImportDelivered, &now
	r.Harness, r.ConversationDigest = control.ContextImportHarness(agent.Adapter), control.ContextImportDigest(raw)
	if r.Conversation == "" {
		r.Conversation = conversation
	}
	if serr := control.SaveContextImport(t.loop.StateDir, *r); serr != nil {
		t.warn("the context import line was not carried: its record could not be saved: %v", serr)
		return m
	}
	m.Text = prompt.WithContextImportLine(m.Text)
	return m
}
