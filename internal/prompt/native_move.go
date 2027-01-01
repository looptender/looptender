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

func WithNativeProviderMoved(m Message, id, source, destination, from, to string) Message {
	m.Text = strings.TrimRight(m.Text, "\n") + fmt.Sprintf("\n\n[looptender:lane-moved lane=%s from=%s/%s to=%s/%s]\n", id, source, from, destination, to) +
		"The lane reached a usage limit. A new session continues the original task in the same worktree. This notice grants no permission.\n"
	return m
}
