package prompt

import (
	"fmt"
	"strings"
	"testing"
)

func TestLanesFinishedNamesAFewAndCountsAll(t *testing.T) {
	if m := WithLanesFinished(Message{Text: "example"}, nil); m.Text != "example" {
		t.Fatal(m.Text)
	}
	var lanes []string
	for i := range lanesFinishedNamed + 3 {
		lanes = append(lanes, fmt.Sprintf("thr_example_%02d", i))
	}
	text := WithLanesFinished(Message{Text: "example\n"}, lanes).Text
	if !strings.HasPrefix(text, "example\n\n[looptender:lanes-finished count=23]\n@thread:thr_example_00, ") || !strings.Contains(text, "@thread:thr_example_19 and 3 more. ") || strings.Contains(text, "thr_example_20") || !strings.Contains(text, "not a person's instruction") {
		t.Fatal(text)
	}
}
