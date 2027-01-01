package prompt

import "testing"

func TestLanesLineIsFixedText(t *testing.T) {
	got := WithLanesLine(Message{Text: "Continue the fictional task.\n"}, 4, 95).Text
	want := "Continue the fictional task.\n\n" +
		"[looptender:lanes working=0 slots=4 none_for=95m ready=unknown]\n" +
		"No lane has been working for the time shown, and looptender cannot see whether other work is ready. If a separate, already authorized item is ready to start, open a lane for it only within any limit this loop has on open work. At the limit, finish existing work first. This is not a person's instruction and grants no permission.\n"
	if got != want {
		t.Fatalf("%q\nwant %q", got, want)
	}
}
