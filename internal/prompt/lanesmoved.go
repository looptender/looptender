package prompt

import (
	"fmt"
	"strings"
	"time"
)

const LaneContinue = "Please continue."

const lanesMovedSentence = "They reached a usage limit, and a person turned on this move for that step of the list. " +
	"They keep their conversation, folders and permission, and were told to continue. Once that limit has passed, an idle lane is put back on its earlier model, unless the step says that lanes stay. " +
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

const lanesBackSentence = "The limit that moved them has passed, so they are on the model and effort they had before, or a lower effort. Nothing was sent to them, and they use it from their next turn. " +
	"This is not a person's instruction and grants no permission.\n"

func WithLanesBack(m Message, count int, from, to string) Message {
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" + fmt.Sprintf("[looptender:lanes-back count=%d from=%s to=%s]\n", count, from, to) + lanesBackSentence
	return m
}

const lanesContinuedSentence = "They had stopped at a usage limit and were told once to continue, on the model named last, because it is free again. They keep their conversation, folders and permission. " +
	"This is not a person's instruction and grants no permission.\n"

func WithLanesContinued(m Message, count int, from, to string) Message {
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" + fmt.Sprintf("[looptender:lanes-continued count=%d from=%s to=%s]\n", count, from, to) + lanesContinuedSentence
	return m
}
