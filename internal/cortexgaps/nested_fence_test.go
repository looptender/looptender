package cortexgaps

import (
	"strings"
	"testing"
)

func TestDecisionRefsInsideALongerFenceAreIgnored(t *testing.T) {
	for name, block := range map[string][]string{
		"four backticks around three": {"````md", "```", "Memory: example-note", "```", "````"},
		"six backticks":               {"``````", "Memory: example-note", "``````"},
		"a nested opening with a tag": {"```md", "```go", "Memory: example-note", "```"},
		"closed by a longer fence":    {"```", "Memory: example-note", "````"},
		"four tildes around three":    {"~~~~", "~~~", "Memory: example-note", "~~~", "~~~~"},
	} {
		got := DecisionRefs([]byte(strings.Join(append(block, "Memory: real-note"), "\n")))
		if len(got) != 1 || got[0].Ref != "real-note" {
			t.Errorf("%s: refs = %+v", name, got)
		}
	}
}
