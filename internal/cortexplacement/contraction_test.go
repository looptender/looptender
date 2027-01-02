package cortexplacement

import "testing"

func TestContractedCannotAndShallReadAsRules(t *testing.T) {
	for _, text := range []string{
		"You cannot push to main.",
		"You can't push to main.",
		"You can’t push to main.",
		"Can't push to main.",
		"Lanes shan't merge.",
		"Lanes shan’t merge.",
	} {
		if !readsAsRule(text) {
			t.Errorf("readsAsRule(%q) = false", text)
		}
	}
}
