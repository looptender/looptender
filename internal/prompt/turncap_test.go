package prompt

import (
	"strings"
	"testing"
)

func TestTheCapNoticeAsksForSmallerStepsAndNotForMoreMoney(t *testing.T) {
	got := WithTurnCap(Message{Text: "example task", GoalID: "example-goal"})
	if !strings.HasPrefix(got.Text, "example task\n\n[keepgoing:turn-cap]\n") || !strings.Contains(got.Text, "reached its spending cap") || !strings.Contains(got.Text, "smaller steps") || got.GoalID != "example-goal" || got.NoticeOnly {
		t.Fatalf("%+v", got)
	}
	for _, word := range []string{"max_budget", "raise", "increase", "config", "setting", "$"} {
		if strings.Contains(strings.ToLower(got.Text), word) {
			t.Errorf("the notice mentions %q: %s", word, got.Text)
		}
	}
}
