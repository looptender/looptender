package report

import (
	"strings"
	"testing"
)

func TestAwayTextIsBuiltOnlyFromItsFields(t *testing.T) {
	for _, tc := range []struct {
		data map[string]any
		want string
	}{
		{map[string]any{"level": "routine", "until": "18:30", "loops": 2}, "Away mode started (Routine), until 18:30 · 2 loops"},
		{map[string]any{"level": "routine", "needs": "refused"}, "Away mode (Routine): a loop is held after a refusal or an account restriction"},
		{map[string]any{"level": "quiet", "needs": "spend"}, "Away mode (Quiet): a loop is held over metered spend"},
		{map[string]any{"level": "quiet", "needs": "send_limit"}, "Away mode (Quiet): a loop reached its send limit"},
		{map[string]any{"level": "quiet", "needs": "complete"}, "Away mode (Quiet): a loop finished"},
		{map[string]any{"level": "quiet", "needs": "config_changed"}, "Away mode (Quiet): a loop is held because its configuration changed or its record cannot be read"},
		{map[string]any{"level": "quiet", "needs": "all_held"}, "Away mode (Quiet): every loop in scope is held"},
		{map[string]any{"level": "quiet", "needs": "example free text"}, "Away mode (Quiet): a loop needs you"},
		{map[string]any{"level": "routine", "needs": "urgent", "waiting": 1}, "Away mode (Routine): a loop has an urgent question · 1 waiting"},
		{map[string]any{"level": "routine", "needs": "urgent", "waiting": "example"}, "Away mode (Routine): a loop has an urgent question"},
		{map[string]any{"level": "routine", "needs": "complete", "waiting": 3}, "Away mode (Routine): a loop finished"},
		{map[string]any{"digest": true, "level": "routine", "held": 1, "needsYou": 0, "decided": 0, "failed": 0, "unread": 0, "notes": 3, "noteLoops": 2}, "So far (Routine): 0 need you · 0 decided · 0 failed · 1 held · 3 urgent notes from 2 loops"},
		{map[string]any{"digest": true, "level": "routine", "held": 1, "needsYou": 0, "decided": 0, "failed": 0, "unread": 0, "notes": 1, "noteLoops": 1}, "So far (Routine): 0 need you · 0 decided · 0 failed · 1 held · 1 urgent note from 1 loop"},
		{map[string]any{"level": "example", "needs": "complete"}, "Away mode (level unknown): a loop finished"},
		{map[string]any{"digest": true, "level": "routine", "held": 3, "needsYou": 2, "decided": 5, "failed": 1, "unread": 0}, "So far (Routine): 2 need you · 5 decided · 1 failed · 3 held"},
		{map[string]any{"digest": true, "level": "routine", "held": 0, "needsYou": 1, "decided": 0, "failed": 0, "unread": 0, "ended": "person"}, "Away mode ended (Routine): 1 need you · 0 decided · 0 failed · 0 held"},
	} {
		if got := AwayText(tc.data); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.data, got, tc.want)
		}
	}
	if got := AwayText(map[string]any{"level": "quiet", "needs": "complete", "loop": "example-loop", "note": "example note"}); strings.Contains(got, "example") {
		t.Errorf("a field outside the closed set reached the text: %q", got)
	}
}
