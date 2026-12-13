package supervise

import (
	"errors"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/reply"
)

const replyAction = "reply"

type ReplyNote struct {
	ID      string `json:"id"`
	Bytes   int    `json:"bytes"`
	Surface string `json:"surface"`
	Outcome string `json:"outcome"`
}

func (t *tick) replyBinding(target string) reply.Binding {
	b := reply.Binding{Target: target}
	if o := t.ctl.Ownership; o != nil {
		b.Generation = o.Generation
	}
	return b
}

func (t *tick) noteReplies(before, after reply.File) {
	was := map[string]string{}
	for _, r := range before.Replies {
		was[r.ID] = r.Status
	}
	for _, r := range after.Replies {
		if s, ok := was[r.ID]; ok && s != r.Status {
			t.res.Replies = append(t.res.Replies, ReplyNote{ID: r.ID, Bytes: r.Bytes, Surface: r.Surface, Outcome: r.Status})
		}
	}
}

func (t *tick) replyUnreadable(err error) {
	if errors.Is(err, reply.ErrUnreadable) {
		t.warn("%v", err)
		return
	}
	t.warn("the reply record could not be updated, so no reply is sent in this check: %v", err)
}

func (t *tick) settleReplies(target string, ended bool) int {
	facts := reply.Facts{Binding: t.replyBinding(target), Ended: ended, Now: t.now}
	if t.opts.DryRun {
		f, err := reply.Load(t.loop.StateDir)
		if err != nil {
			t.replyUnreadable(err)
			return 0
		}
		f, _ = reply.Settle(f, facts)
		return len(reply.Due(f, facts.Binding, t.now))
	}
	var before reply.File
	f, err := reply.Update(t.loop.StateDir, func(f *reply.File) (bool, error) {
		if len(f.Replies) == 0 {
			return false, nil
		}
		before = reply.File{Version: f.Version, Replies: append([]reply.Reply(nil), f.Replies...)}
		next, changed := reply.Settle(*f, facts)
		*f = next
		return changed, nil
	})
	if err != nil {
		t.replyUnreadable(err)
		return 0
	}
	t.noteReplies(before, f)
	return len(reply.Due(f, facts.Binding, t.now))
}

func (t *tick) loopEnded(gate decide.Control) bool {
	if gate.Completed {
		return true
	}
	a, err := control.LoadArchive(t.loop.StateDir)
	return err == nil && a != nil
}

func (t *tick) carryReplies(d decide.Decision, m prompt.Message) {
	t.carried = nil
	if decide.CarriesReplies(d, t.decisionInput.Obs) && !m.NoticeOnly && !t.observedOnly() {
		t.carried = t.takeReplies(t.res.Target)
	}
}

func (t *tick) takeReplies(target string) []reply.Reply {
	b := t.replyBinding(target)
	var taken []reply.Reply
	var before reply.File
	f, err := reply.Update(t.loop.StateDir, func(f *reply.File) (bool, error) {
		taken = reply.Due(*f, b, t.now)
		if len(taken) == 0 {
			return false, nil
		}
		before = reply.File{Version: f.Version, Replies: append([]reply.Reply(nil), f.Replies...)}
		*f = reply.Mark(*f, reply.IDs(taken), reply.Unknown, t.now)
		return true, nil
	})
	if err != nil {
		t.replyUnreadable(err)
		return nil
	}
	t.noteReplies(before, f)
	return taken
}

func (t *tick) repliesSent(taken []reply.Reply, err error) {
	if len(taken) == 0 {
		return
	}
	status := reply.Sent
	var refused adapter.ErrNotStarted
	var unsupported adapter.ErrUnsupported
	switch {
	case errors.As(err, &refused), errors.As(err, &unsupported):
		status = reply.Failed
	case err != nil:
		status = reply.Unknown
	}
	if status != reply.Unknown {
		if _, werr := reply.Update(t.loop.StateDir, func(f *reply.File) (bool, error) {
			*f = reply.Mark(*f, reply.IDs(taken), status, t.now)
			return true, nil
		}); werr != nil {
			t.warn("a person's reply was handed to the session but its outcome could not be recorded, so it stays marked as possibly not arrived and is not sent again: %v", werr)
			status = reply.Unknown
		}
	}
	carried := map[string]bool{}
	for _, r := range taken {
		carried[r.ID] = true
	}
	for i, n := range t.res.Replies {
		if carried[n.ID] {
			t.res.Replies[i].Outcome = status
		}
	}
}

func (t *tick) untakeReplies() {
	if len(t.carried) == 0 {
		return
	}
	ids := reply.IDs(t.carried)
	t.carried = nil
	if _, err := reply.Update(t.loop.StateDir, func(f *reply.File) (bool, error) {
		*f = reply.Unmark(*f, ids)
		return true, nil
	}); err != nil {
		t.warn("a person's reply was not sent in this check but could not be returned to waiting, so it stays marked as possibly not arrived: %v", err)
		return
	}
	returned := map[string]bool{}
	for _, id := range ids {
		returned[id] = true
	}
	kept := t.res.Replies[:0]
	for _, n := range t.res.Replies {
		if !returned[n.ID] {
			kept = append(kept, n)
		}
	}
	t.res.Replies = kept
}

func replyBytes(taken []reply.Reply) int {
	n := 0
	for _, r := range taken {
		n += r.Bytes
	}
	return n
}
