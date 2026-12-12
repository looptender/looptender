package supervise

import (
	"github.com/looptender/looptender/internal/loopmsg"
	"github.com/looptender/looptender/internal/prompt"
)

func (t *tick) messagesDir() (string, error) {
	if t.opts.MessagesDir != "" {
		return t.opts.MessagesDir, nil
	}
	return loopmsg.Dir()
}

func (t *tick) messageNoticeText(text prompt.Message) (prompt.Message, []string) {
	if t.opts.DryRun {
		return text, nil
	}
	dir, err := t.messagesDir()
	if err != nil {
		t.warn("loop messages could not be located; none were delivered: %v", err)
		return text, nil
	}
	msgs, err := loopmsg.Deliverable(dir, loopmsg.KeyOf(t.loop.StateDir), t.now)
	if err != nil {
		t.warn("loop messages could not be read; none were delivered: %v", err)
		return text, nil
	}
	if len(msgs) == 0 {
		return text, nil
	}
	var order []string
	counts := map[string]int{}
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if counts[m.From.Name] == 0 {
			order = append(order, m.From.Name)
		}
		counts[m.From.Name]++
		ids = append(ids, m.ID)
	}
	lines := make([]string, 0, len(order))
	for _, from := range order {
		lines = append(lines, prompt.MessageLine(from, counts[from], t.cfg.Path()))
	}
	return prompt.WithMessages(text, lines), ids
}

func (t *tick) messageNoticeSent(ids []string, err error) {
	if len(ids) == 0 || err != nil || t.opts.DryRun {
		return
	}
	dir, derr := t.messagesDir()
	if derr == nil {
		derr = loopmsg.MarkDelivered(dir, loopmsg.KeyOf(t.loop.StateDir), ids, t.now)
	}
	if derr != nil {
		t.warn("loop messages were carried in the wake but could not be marked delivered; they will be carried again: %v", derr)
		return
	}
	t.res.LoopMessages = len(ids)
}
