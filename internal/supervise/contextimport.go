package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
)

func (t *tick) withContextImportLine(m prompt.Message) (prompt.Message, string) {
	if t.opts.DryRun || m.NoticeOnly || m.GoalForm == prompt.GoalShort {
		return m, ""
	}
	r, err := control.LoadContextImport(t.loop.StateDir)
	if err != nil || r == nil || r.State != control.ContextImportRequested {
		return m, ""
	}
	m.Text = prompt.WithContextImportLine(m.Text)
	return m, r.RunID
}

func (t *tick) contextImportLineSent(a adapter.Adapter, runID string, err error) {
	if runID == "" || err != nil {
		return
	}
	held, lerr := lock.AcquireNamed(t.loop.StateDir, lock.Control)
	if lerr != nil {
		t.warn("the context import request could not be marked delivered (control lock); it may be carried again on the next full wake")
		return
	}
	defer held.Release()
	id := ""
	if k, ok := a.(adapter.ConversationKeyer); ok {
		if key, known := k.ConversationKey(); known {
			id = key
		}
	}
	if id == "" && t.loop.BB != nil {
		id = t.loop.BB.Thread
	}
	if serr := control.MarkContextImportDelivered(t.loop.StateDir, runID, control.ContextImportHarness(t.loop.Adapter), control.ContextImportDigest(id), t.now); serr != nil {
		t.warn("the context import request could not be marked delivered: %v", serr)
	}
}
