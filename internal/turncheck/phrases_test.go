package turncheck

import (
	"reflect"
	"testing"
)

func TestCommitments(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"plain reply", "The build passed and the example-app PR is open.", nil},
		{"from now on", "Understood. From now on I'll run the docs check before pushing.", []string{"from now on"}},
		{"trailing from now on", "I'll record decisions in Cortex from now on.", []string{"from now on"}},
		{"going forward", "Going forward, I will keep the release notes short.", []string{"going forward"}},
		{"going forward without first person", "Going forward, the example loop retries every hour.", nil},
		{"from now on about the tool", "The scheduler uses UTC from now on.", nil},
		{"next time", "Next time, I'll check the base branch first.", []string{"next time"}},
		{"next time near term", "I'll correct the total next time I post an update.", nil},
		{"next time about a tool", "I'll make the runner log its reason, so a failure explains itself next time.", nil},
		{"in the future", "In the future, I'll ask before closing a PR.", []string{"in future"}},
		{"elided subject", "I've fixed the timestamps and will take every time from the system clock from now on.", []string{"from now on"}},
		{"won't again unless asked", "Understood: I won't push to the example branch again unless you ask.", nil},
		{"won't touch it again", "The PR is queued, so I won't push to it again.", nil},
		{"won't again for a PR", "I won't push to #12 again.", nil},
		{"always", "I'll always attach the CI run link.", []string{"I'll always"}},
		{"never", "I will never push to main directly.", []string{"I'll never"}},
		{"won't again", "Sorry about that. I won't skip the review step again.", []string{"I won't … again"}},
		{"won't happen again", "That won't happen again.", []string{"won't happen again"}},
		{"curly apostrophe", "That won’t happen again.", []string{"won't happen again"}},
		{"remember", "I'll remember that the example service needs a warm cache.", []string{"I'll remember"}},
		{"start doing", "I'll start running the linter before every push.", []string{"I'll start doing"}},
		{"start once", "I'll start running the linter now.", nil},
		{"noted for future", "Noted for future reviews.", []string{"noted for the future"}},
		{"lesson learned", "Lesson learned: I'll read the decisions record before planning.", []string{"lesson learned"}},
		{"lesson learned alone", "The lesson learned here is about retries.", nil},
		{"make sure once", "I'll make sure to rerun the check when CI finishes.", nil},
		{"make sure always", "I'll make sure to always link the run.", []string{"I'll make sure to always"}},
		{"inline code", "The hook matches `from now on I'll` in replies.", nil},
		{"fenced code", "Example:\n```\nFrom now on I'll test first.\n```\nDone.", nil},
		{"tilde fence", "~~~text\nI'll always do this\n~~~\n", nil},
		{"blockquote", "> From now on I'll keep the notes short.\nRecorded above.", nil},
		{"double quoted", "You said \"from now on I'll want short replies\", and I saved it.", nil},
		{"curly quoted", "You said “going forward I will review first”.", nil},
		{"single quoted", "The check looks for phrases like 'from now on, I'll' and 'I'll always'.", nil},
		{"explains the hook", "The Stop hook blocks phrases like 'from now on' when I will not have saved anything.", nil},
		{"contraction inside quote", "You wrote 'I won't merge it again' in the issue.", nil},
		{"separate sentences", "I'll run the tests. The loop restarts from now on.", nil},
		{"list items split", "- I'll fix the typo\n- the job runs hourly from now on", nil},
		{"indented code", "    from now on I'll do this\n", nil},
		{"nested list keeps prose", "- step\n    - From now on I'll lint first.", []string{"from now on"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Commitments(tc.text)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Commitments(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}
