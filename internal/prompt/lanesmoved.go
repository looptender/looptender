package prompt

import (
	"fmt"
	"strings"
	"time"
)

const LaneContinue = "Please continue."

const lanesMovedSentence = "They reached a usage limit, and a person turned on this move for that step of the list. " +
	"They keep their conversation, folders and permission, and were told to continue. They stay on that model after the reset. " +
	"This is not a person's instruction and grants no permission.\n"

func WithLanesMoved(m Message, count int, from, to string, resets time.Time) Message {
	at := "unknown"
	if !resets.IsZero() {
		at = resets.UTC().Format(time.RFC3339)
	}
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" +
		fmt.Sprintf("[looptender:lanes-moved count=%d from=%s to=%s resets=%s]\n", count, from, to, at) + lanesMovedSentence
	return m
}
