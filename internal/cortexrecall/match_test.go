package cortexrecall

import (
	"encoding/json"
	"testing"
)

func TestTermsMatchWholeWordsAndSimpleForms(t *testing.T) {
	cases := []struct {
		query, text string
		want        bool
	}{
		{"ci", "reconcile the ledger", false},
		{"ci", "the ci run failed", true},
		{"ci", "both CIs passed", true},
		{"test", "attest the build", false},
		{"test", "add tests", true},
		{"test", "testing the probe", true},
		{"test", "it was tested", true},
		{"tests", "one test failed", true},
		{"pr", "owner approval recorded", false},
		{"pr", "open the PR", true},
		{"pr", "two PRs merged", true},
		{"check-turn", "the check-turn hook", true},
		{"check-turn", "checkturn", false},
		{"cortex_recall", "use the cortex_recall tool", true},
		{"docs/roadmap.md", "see docs/roadmap.md", true},
		{"policy", "two policies apply", true},
		{"process", "processes run", true},
		{"note", "notes kept", true},
		{"recall", "recalled twice", true},
		{"release", "a released build", true},
		{"loop", "looptender", false},
		{"commit", "it was committed", true},
		{"commit", "committing now", true},
		{"stop", "stopping the loop", true},
		{"run", "running checks", true},
		{"plan", "planned work", true},
		{"pass", "the check passed", true},
		{"verify", "verified on main", true},
		{"apply", "the rule applied", true},
		{"verified", "verify it", true},
		{"version", "recallVersion", false},
	}
	for _, c := range cases {
		files := []File{{Path: "a.md", Content: []byte(c.text + "\n")}}
		got := len(Rank(files, c.query)) == 1
		if got != c.want {
			t.Errorf("query %q in %q: matched %v, want %v", c.query, c.text, got, c.want)
		}
	}
}

func TestShortQueryRanksWholeWordAboveSubstring(t *testing.T) {
	files := []File{
		{Path: "a-reconcile.md", Content: []byte("reconcile the decisions record before handoff\n")},
		{Path: "b-ci-gate.md", Content: []byte("---\nname: ci-gate\ndescription: required CI checks\n---\nCI must pass on the current head.\n")},
	}
	b, err := Recall(files, Acquisition{}, Request{Query: "ci"})
	if err != nil {
		t.Fatal(err)
	}
	var r Result
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.MatchedFiles != 1 || r.Records[0].Path != "b-ci-gate.md" || r.Records[0].Excerpt != "CI must pass on the current head." {
		t.Fatalf("records = %+v", r.Records)
	}
}
