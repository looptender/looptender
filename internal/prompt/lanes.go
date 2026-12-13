package prompt

import (
	"fmt"
	"strings"
)

const laneNoticeTail = "Looptender has not read the lanes' output and has not messaged, retried or stopped them. " +
	"A turn ending is not completion: review each lane's handoff and evidence before acting on it. " +
	"When you start lanes, and when the person asks, list them with their state and where to see each in Studio; `lanes list` prints both. " +
	"This notice is sent once per lane.\n"

func WithLanes(m Message, lines []string) Message {
	if len(lines) == 0 {
		return m
	}
	m.Text += fmt.Sprintf("\n\n[looptender:lanes-finished count=%d]\n%s\n%s", len(lines), strings.Join(lines, "\n"), laneNoticeTail)
	return m
}

func LanesOnly(lines []string, running int) Message {
	return Message{NoticeOnly: true, Text: fmt.Sprintf("[looptender:lanes-finished count=%d running=%d]\n%s\n"+
		"%d other lane(s) or child conversation(s) are still running. This is not an instruction to continue the task. %s",
		len(lines), running, strings.Join(lines, "\n"), running, laneNoticeTail)}
}
