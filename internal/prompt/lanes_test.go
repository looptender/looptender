package prompt

import (
	"strings"
	"testing"
)

func TestFinishedLanesNoticeAsksToSayWhereLanesAreInStudio(t *testing.T) {
	line := "Looptender lane docs: settled, outcome complete. Details: looptender lanes show -c /example/loop.yaml docs"
	want := "When you start lanes, and when the person asks, list them with their state and where to see each in Studio; `lanes list` prints both."
	for name, m := range map[string]Message{
		"with a wake": WithLanes(Message{Text: "Continue the fictional task."}, []string{line}),
		"lanes only":  LanesOnly([]string{line}, 1),
	} {
		if strings.Count(m.Text, want) != 1 || strings.Count(m.Text, "Studio") != 1 {
			t.Errorf("%s:\n%s", name, m.Text)
		}
	}
	if m := WithLanes(Message{Text: "Continue the fictional task."}, nil); strings.Contains(m.Text, "Studio") {
		t.Errorf("no lanes, no notice: %q", m.Text)
	}
}
