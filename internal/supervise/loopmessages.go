package supervise

import (
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/loopmsg"
	"github.com/looptender/looptender/internal/prompt"
)

const maxMessageLines = 8

type messageCarry struct {
	lines   []string
	ids     []string
	carried bool
}

func (t *tick) messagesDir() (string, error) {
	if t.opts.MessagesDir != "" {
		return t.opts.MessagesDir, nil
	}
	return loopmsg.Dir()
}

func (t *tick) messageProblem(problem string, err error) {
	t.warn("loop messages: %s; nothing was carried: %v", problemWords(problem), err)
	if serr := loopmsg.SaveCarryProblem(t.loop.StateDir, loopmsg.CarryProblem{At: t.now, Problem: problem}); serr != nil {
		t.warn("loop messages: the problem could not be recorded for status: %v", serr)
	}
}

func problemWords(problem string) string {
	if problem == loopmsg.ProblemUnwritable {
		return "the mailbox could not be written"
	}
	return "the mailbox or the allowed pairs could not be read"
}

func (t *tick) clearMessageProblem() {
	if err := loopmsg.ClearCarryProblem(t.loop.StateDir); err != nil {
		t.warn("loop messages: an earlier problem record could not be removed: %v", err)
	}
}

func (t *tick) planMessages(d decide.Decision) {
	t.messages = messageCarry{}
	if t.opts.DryRun || d.HostOverloadWake {
		return
	}
	dir, err := t.messagesDir()
	if err != nil {
		t.messageProblem(loopmsg.ProblemUnreadable, err)
		return
	}
	msgs, err := loopmsg.Deliverable(dir, loopmsg.KeyOf(t.loop.StateDir), t.now)
	if err != nil {
		t.messageProblem(loopmsg.ProblemUnreadable, err)
		return
	}
	if len(msgs) == 0 {
		t.clearMessageProblem()
		return
	}
	var order []string
	counts := map[string]int{}
	for _, m := range msgs {
		if counts[m.From.Name] == 0 {
			order = append(order, m.From.Name)
		}
		counts[m.From.Name]++
	}
	shown := order
	if len(shown) > maxMessageLines {
		shown = order[:maxMessageLines]
	}
	carry := map[string]bool{}
	for _, from := range shown {
		carry[from] = true
		t.messages.lines = append(t.messages.lines, prompt.MessageLine(from, counts[from], t.cfg.Path()))
	}
	if more := len(order) - len(shown); more > 0 {
		t.messages.lines = append(t.messages.lines, prompt.MoreMessagesLine(more, t.cfg.Path()))
	}
	for _, m := range msgs {
		if carry[m.From.Name] {
			t.messages.ids = append(t.messages.ids, m.ID)
		}
	}
}

func (t *tick) carryMessages(text prompt.Message) prompt.Message {
	if len(t.messages.ids) == 0 {
		return text
	}
	dir, err := t.messagesDir()
	if err == nil {
		err = loopmsg.MarkDelivered(dir, loopmsg.KeyOf(t.loop.StateDir), t.messages.ids, t.now)
	}
	if err != nil {
		t.messageProblem(loopmsg.ProblemUnwritable, err)
		t.messages = messageCarry{}
		return text
	}
	t.clearMessageProblem()
	t.messages.carried = true
	t.res.LoopMessages = len(t.messages.ids)
	return prompt.WithMessages(text, t.messages.lines)
}

func (t *tick) messagesSent(err error) {
	if !t.messages.carried || err == nil {
		return
	}
	t.res.LoopMessages = 0
	dir, derr := t.messagesDir()
	if derr == nil {
		derr = loopmsg.Requeue(dir, loopmsg.KeyOf(t.loop.StateDir), t.messages.ids, t.now)
	}
	if derr != nil {
		t.warn("loop messages: the wake may not have arrived and its messages could not be queued again; they stay readable with messages read: %v", derr)
	}
}
