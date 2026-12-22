package prompt

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const awayExampleLine = "[looptender:away id=aw-7f3c level=routine until=2030-03-04T12:40Z extras=- record=away/state.json]\n"

func setAwayLine(t *testing.T, line string) {
	t.Helper()
	old := AwayWakeLine
	AwayWakeLine = func(config.Loop) string { return line }
	t.Cleanup(func() { AwayWakeLine = old })
}

func TestEveryWakeShapeCarriesTheAwayLineOnce(t *testing.T) {
	for _, named := range []bool{true, false} {
		for _, c := range []struct {
			name                    string
			promptGoal, diff, short bool
		}{
			{name: "without prompt_goal"},
			{name: "full prompt_goal", promptGoal: true},
			{name: "prompt_goal_on_change full", promptGoal: true, diff: true},
			{name: "prompt_goal_on_change short", promptGoal: true, diff: true, short: true},
		} {
			stateDir, _ := cortexFixture(t, named)
			loop := config.Loop{Name: "example-loop", StateDir: stateDir, Prompt: "Keep going.", PromptGoal: c.promptGoal, PromptGoalOnChange: c.diff}
			compose := func() string {
				m, err := ComposeWakeOnChange(loop, WakeFacts{}, func(string, uint64) bool { return c.short })
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				return m.Text
			}
			before := compose()
			setAwayLine(t, awayExampleLine)
			during := compose()
			if strings.Count(during, "\n"+awayExampleLine) != 1 || strings.Contains(before, "looptender:away") {
				t.Fatalf("%s (memory %v): the line is not there once, on a line of its own:\n%s", c.name, named, during)
			}
			if strings.Join(strings.Fields(strings.Replace(during, awayExampleLine, "", 1)), " ") != strings.Join(strings.Fields(before), " ") {
				t.Fatalf("%s: the line changed something else:\n%s", c.name, during)
			}
			setAwayLine(t, "")
			if after := compose(); after != before {
				t.Fatalf("%s: ending did not restore the wake byte for byte", c.name)
			}
		}
	}
}
