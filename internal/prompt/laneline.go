package prompt

import (
	"fmt"
	"strings"
)

const lanesLineSentence = "No lane has been working for the time shown, and looptender cannot see whether other work is ready. " +
	"If a separate, already authorized item is ready to start, open a lane for it only within any limit this loop has on open work. At the limit, finish existing work first. " +
	"This is not a person's instruction and grants no permission.\n"

func WithLanesLine(m Message, slots, minutes int) Message {
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" +
		fmt.Sprintf("[looptender:lanes working=0 slots=%d none_for=%dm ready=unknown]\n", slots, minutes) + lanesLineSentence
	return m
}
