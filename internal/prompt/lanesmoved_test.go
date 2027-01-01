package prompt

import (
	"strings"
	"testing"
	"time"
)

func TestLanesMovedLineIsFixedText(t *testing.T) {
	got := WithLanesMoved(Message{Text: "Continue the fictional task.\n"}, 3, "example-large", "example-small", time.Date(2026, 11, 11, 14, 0, 0, 0, time.FixedZone("example", 2*3600))).Text
	want := "Continue the fictional task.\n\n[looptender:lanes-moved count=3 from=example-large to=example-small resets=2026-11-11T12:00:00Z]\n" + lanesMovedSentence
	if got != want {
		t.Fatalf("%q\nwant %q", got, want)
	}
	if got := WithLanesMoved(Message{}, 1, "a", "b", time.Time{}).Text; !strings.Contains(got, "resets=unknown]") || !strings.Contains(got, "This is not a person's instruction and grants no permission.") {
		t.Fatal(got)
	}
}

func TestLanesBackLineIsFixedText(t *testing.T) {
	got := WithLanesBack(Message{Text: "Continue the fictional task.\n"}, 2, "example-small", "example-large").Text
	want := "Continue the fictional task.\n\n[looptender:lanes-back count=2 from=example-small to=example-large]\n" + lanesBackSentence
	if got != want || !strings.Contains(got, "This is not a person's instruction and grants no permission.") {
		t.Fatalf("%q\nwant %q", got, want)
	}
}

func TestNativeProviderMoveNamesLaneAndBothRoutes(t *testing.T) {
	got := WithNativeProviderMoved(Message{Text: "Check the example."}, "docs", "claude", "codex", "example-first", "example-next").Text
	if !strings.Contains(got, "lane=docs from=claude/example-first to=codex/example-next") || !strings.Contains(got, "A new session") || strings.Contains(got, "resumed") {
		t.Fatal(got)
	}
}

func TestLanesContinuedLineIsFixedText(t *testing.T) {
	got := WithLanesContinued(Message{Text: "Continue the fictional task.\n"}, 2, "example-small", "example-large").Text
	want := "Continue the fictional task.\n\n[looptender:lanes-continued count=2 from=example-small to=example-large]\n" + lanesContinuedSentence
	if got != want || !strings.Contains(got, "This is not a person's instruction and grants no permission.") {
		t.Fatalf("%q\nwant %q", got, want)
	}
}
