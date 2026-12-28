package state

import (
	"testing"
	"time"
)

func TestRestrictionRecordedSameTurn(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		recorded     *RestrictionRecorded
		target, turn string
		lastSend     time.Time
		want         bool
	}{
		"nothing recorded":            {nil, "primary", "a", time.Time{}, false},
		"the same named turn":         {&RestrictionRecorded{Target: "primary", Turn: "a", At: at}, "primary", "a", at.Add(time.Hour), true},
		"another named turn":          {&RestrictionRecorded{Target: "primary", Turn: "a", At: at}, "primary", "b", time.Time{}, false},
		"another route":               {&RestrictionRecorded{Target: "primary", Turn: "a", At: at}, "spare", "a", time.Time{}, false},
		"unnamed, nothing sent since": {&RestrictionRecorded{Target: "primary", At: at}, "primary", "", at.Add(-time.Hour), true},
		"unnamed, sent since":         {&RestrictionRecorded{Target: "primary", At: at}, "primary", "", at.Add(time.Hour), false},
		"unnamed, sent at that check": {&RestrictionRecorded{Target: "primary", At: at}, "primary", "", at, false},
		"named once, sent since":      {&RestrictionRecorded{Target: "primary", Turn: "a", At: at}, "primary", "", at.Add(time.Hour), false},
	} {
		dir := t.TempDir()
		if err := SaveRestrictionRecorded(dir, tc.recorded); err != nil {
			t.Fatal(err)
		}
		if got := LoadRestrictionRecorded(dir).SameTurn(tc.target, tc.turn, tc.lastSend); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
