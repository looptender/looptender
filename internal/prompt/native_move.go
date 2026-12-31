package prompt

import (
	"fmt"
	"strings"
	"time"
)

func WithNativeLaneMoved(m Message, from, to string, reset time.Time) Message {
	at := "unknown"
	if !reset.IsZero() {
		at = reset.UTC().Format(time.RFC3339)
	}
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" + fmt.Sprintf("[looptender:lanes-moved count=1 from=%s to=%s resets=%s]\n", from, to, at) +
		"A lane reached a usage limit and resumed its session on a step a person enabled. Its access did not increase. It stays on that model after the reset. This is not a person's instruction and grants no permission.\n"
	return m
}
