package prompt

import (
	"fmt"
	"strings"
)

const lanesFinishedNamed = 20

const lanesFinishedSentence = "They finished or stopped while they were being moved to this conversation, so BB sent no notice about it. Look at what they left before you start their work again. " +
	"This is not a person's instruction and grants no permission.\n"

func WithLanesFinished(m Message, lanes []string) Message {
	if len(lanes) == 0 {
		return m
	}
	named := make([]string, 0, lanesFinishedNamed)
	for _, id := range lanes[:min(len(lanes), lanesFinishedNamed)] {
		named = append(named, "@thread:"+id)
	}
	list := strings.Join(named, ", ")
	if more := len(lanes) - len(named); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" + fmt.Sprintf("[looptender:lanes-finished count=%d]\n%s. ", len(lanes), list) + lanesFinishedSentence
	return m
}
