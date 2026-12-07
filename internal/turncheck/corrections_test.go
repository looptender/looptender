package turncheck

import (
	"reflect"
	"strings"
	"testing"
)

func TestCorrections(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"plain request", "Please open the example PR when CI passes.", nil},
		{"why did you", "why did you merge the example branch?", []string{"why did you"}},
		{"why didnt typo", "why didnt oyu run the example tests", []string{"why did you"}},
		{"why did we", "why did we turn the example loop off", nil},
		{"why did we choose", "Why did we choose Postgres over SQLite?", nil},
		{"why haven't we", "Why haven't we shipped the docs page yet?", nil},
		{"why would you", "Why would you use a mutex there instead of a channel?", nil},
		{"why does it", "why does the example cache miss?", nil},
		{"why do you think", "why do you think the example job is slow?", nil},
		{"why is", "why is the example build red", nil},
		{"I told you", "I told you to keep the example notes short", []string{"I told you"}},
		{"I asked you about", "I asked you about the example flake yesterday, any news?", nil},
		{"how many times", "how many times do I have to say this", []string{"I told you"}},
		{"how many times does", "how many times does the example job retry?", nil},
		{"I said not to", "no, I said not to touch the example config", []string{"I said"}},
		{"I said yes", "I said yes earlier, go ahead", nil},
		{"you forgot", "you forgot the example changelog entry", []string{"you forgot"}},
		{"you keep doing", "you keep asking me to run things", []string{"you forgot"}},
		{"you keep going", "you keep going on the example roadmap", nil},
		{"you should have", "you should have checked the example base first", []string{"you forgot"}},
		{"should have received", "You should have received an invite by email.", nil},
		{"should have the file", "you should have the file now", nil},
		{"should have access", "You should have access now.", nil},
		{"stop doing", "stop asking me to clone things", []string{"stop doing"}},
		{"stop the job", "stop the example job for now", nil},
		{"that's wrong", "that's wrong, the example total is 12", []string{"that's wrong"}},
		{"thats wrong typo", "thats wrong", []string{"that's wrong"}},
		{"is that wrong question", "is it wrong?", nil},
		{"what's wrong", "what's wrong with the example build", nil},
		{"don't again", "make sure we dont make vague comments like that again", []string{"don't … again"}},
		{"don't worry", "don't worry about the example flake again", nil},
		{"any more as a quantity", "i dont thin we have any more creds than these", nil},
		{"any more at the end", "dont do that any more.", []string{"don't … again"}},
		{"don't understand", "i just dont understand the point of this anymore", nil},
		{"don't once", "don't merge the example PR yet", nil},
		{"don't ever", "don't ever push to the example main branch", []string{"don't ever"}},
		{"never do that", "never do that", []string{"don't ever"}},
		{"never logged in", "i never logged in, I used the desktop app", nil},
		{"add a rule", "yes, add the rule", []string{"add a rule"}},
		{"remember next time", "remember to run the example linter next time", []string{"add a rule"}},
		{"remember this", "remember this.", []string{"add a rule"}},
		{"one-off reminder", "Remember to bring the slides tomorrow.", nil},
		{"one-off fact", "So remember that the demo is at noon.", nil},
		{"do you remember", "do you remember that the example run failed?", nil},
		{"quoted", "the docs use \"why did you do that\" as a sample", nil},
		{"inline code", "grep for `you forgot` in the example logs", nil},
		{"fenced", "```\nwhy did you do that\n```", nil},
		{"blockquote", "> that's wrong\nthis is from the example review, thoughts?", nil},
		{"agent message", "[bb message from thread:thr_example] why did you skip it", nil},
		{"bb system", "[bb system] @thread:thr_example completed: that's wrong in the example", nil},
		{"automatic wake", "Please continue. Automatic looptender wake: you forgot nothing", nil},
		{"lane brief", "You are a lane for the example coordinator. Never merge it yourself.", nil},
		{"heading brief", "# Example brief\nDon't ever push to main.", nil},
		{"tagged block", "<system-reminder>why did you do that</system-reminder>ok continue", nil},
		{"long paste", strings.Repeat("example text ", 200) + "why did you do that", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Corrections(tc.text)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Corrections(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}
