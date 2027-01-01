package decide

import (
	"slices"
	"testing"
)

func TestEffortIsNeverTakenAsLowerWhenThatIsNotKnown(t *testing.T) {
	for _, c := range []struct {
		from, to string
		raised   bool
	}{
		{"max", "high", false}, {"high", "high", false}, {"high", "max", true}, {"none", "low", true}, {"max", "ultracode", false}, {"ultracode", "max", true}, {"ultracode", "ultra", true}, {"xhigh", "ultracode", true},
		{"example", "example", false}, {"example", "low", true}, {"low", "example", true}, {"", "low", false},
	} {
		if got := EffortRaised(c.from, c.to); got != c.raised {
			t.Errorf("%s to %s: %v", c.from, c.to, got)
		}
	}
	if got := EffortsDownFrom("medium"); !slices.Equal(got, []string{"medium", "low", "minimal", "none"}) {
		t.Errorf("%v", got)
	}
	if got := EffortsDownFrom("ultracode"); !slices.Equal(got[:3], []string{"ultracode", "xhigh", "high"}) {
		t.Errorf("%v", got)
	}
	if got := EffortsDownFrom("max"); !slices.Equal(got[:2], []string{"max", "xhigh"}) {
		t.Errorf("%v", got)
	}
	if got := EffortsDownFrom("example"); !slices.Equal(got, []string{"example"}) {
		t.Errorf("%v", got)
	}
	if got := EffortToRestore("max", "high", "high"); got != "max" {
		t.Errorf("not restored: %s", got)
	}
	if got := EffortToRestore("max", "high", "low"); got != "low" {
		t.Errorf("a person's lower effort was raised to %s", got)
	}
	if got := EffortToRestore("", "", "low"); got != "low" {
		t.Errorf("a record without an effort raised it to %s", got)
	}
}
