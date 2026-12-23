package cortexindex

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseLeftOutReadsOneShortReason(t *testing.T) {
	for _, c := range []struct{ name, front, reason, problem string }{
		{"top level", "left_out_of_index: old results, kept for comparison", "old results, kept for comparison", ""},
		{"under metadata", "metadata:\n  type: project\n  left_out_of_index: history", "history", ""},
		{"quoted", `left_out_of_index: "history: replaced in spring"`, "history: replaced in spring", ""},
		{"blank line after", "left_out_of_index: history\n\nname: example", "history", ""},
		{"empty", "left_out_of_index:", "", "no reason is given"},
		{"empty quotes", `left_out_of_index: ""`, "", "no reason is given"},
		{"list below", "left_out_of_index:\n  - history", "", "one line"},
		{"second line", "left_out_of_index: history\n  and more", "", "one line"},
		{"true", "left_out_of_index: true", "", "in words"},
		{"No", "left_out_of_index: No", "", "in words"},
		{"number", "left_out_of_index: 2030", "", "in words"},
		{"inline list", "left_out_of_index: [history]", "", "plain text"},
		{"block text", "left_out_of_index: |\nname: example", "", "plain text"},
		{"unclosed quote", `left_out_of_index: "history`, "", "unclosed quote"},
		{"too long", "left_out_of_index: " + strings.Repeat("a", MaxLeftOutReasonBytes+1), "", "over 200 bytes"},
		{"escape character", "left_out_of_index: history\x1b[2J", "", "cannot be shown"},
		{"invalid text", "left_out_of_index: history\xff", "", "cannot be shown"},
		{"twice", "left_out_of_index: history\nleft_out_of_index: results", "", "more than once"},
		{"inside another field", "description: |\n  left_out_of_index: history", "", "top level or under metadata"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, content := range []string{"---\n" + c.front + "\n---\nBody.\n", strings.ReplaceAll("---\n"+c.front+"\n---\nBody.\n", "\n", "\r\n")} {
				m, ok := ParseLeftOut([]byte(content))
				if !ok || m.Reason != c.reason || (m.Problem == "") != (c.problem == "") || !strings.Contains(m.Problem, c.problem) {
					t.Fatalf("%q: ok=%t %+v", content, ok, m)
				}
			}
		})
	}
	for _, content := range []string{
		"left_out_of_index: history\n",
		"---\nname: example\n---\nleft_out_of_index: history\n",
		"---\nname: example\nleft_out: history\n---\n",
		"---\nname: example\nleft_out_of_index: history\n",
	} {
		if m, ok := ParseLeftOut([]byte(content)); ok {
			t.Fatalf("%q read as a mark: %+v", content, m)
		}
	}
}

func TestLeftOutMarksInTheCheck(t *testing.T) {
	index := "- [Cache size](cache-size.md) — four directories\n- [Queue approval](queue-approval.md) — example approval\n"
	files := []File{
		noteFile("cache-size.md", "name: cache-size\ndescription: Example cache directories"),
		noteFile("queue-approval.md", "name: queue-approval\ndescription: Example queue page"),
		noteFile("old-results.md", "name: old-results\ndescription: Example results from spring"),
		noteFile("deploy-rule.md", "name: deploy-rule\ndescription: Example deploys run on weekdays"),
		noteFile("bad-mark.md", "name: bad-mark\ndescription: Example page with a bad mark"),
		noteFile("forgotten.md", "name: forgotten\ndescription: Example page nobody listed"),
		noteFile("old-rule.md", "name: old-rule\ndescription: Example rule replaced since\nstatus: superseded"),
	}
	in := Input{Index: []byte(index), Files: files, LeftOut: []LeftOut{
		{Path: "bad-mark.md", Problem: "no reason is given"},
		{Path: "cache-size.md", Reason: "example history"},
		{Path: "deploy-rule.md", Reason: "example history", Rule: "it holds a person_decision record"},
		{Path: "old-results.md", Reason: "example results"},
		{Path: "old-rule.md", Reason: "replaced", Rule: "it holds a person_decision record"},
		{Path: "queue-approval.md", Reason: "example history"},
	}}
	r := Check(in)
	got := map[string]string{}
	for _, f := range r.Findings {
		got[f.Kind+" "+f.Target] = f.Action
	}
	want := map[string]string{
		"left_out_unreadable bad-mark.md":        ActionFixMark,
		"unindexed_note bad-mark.md":             ActionAddLine,
		"unindexed_note forgotten.md":            ActionAddLine,
		"left_out_but_indexed cache-size.md":     ActionRemoveLineOrMark,
		"left_out_but_indexed queue-approval.md": ActionRemoveMark,
		"left_out_rule deploy-rule.md":           ActionAddLineRemoveMark,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %v\nwant %v", got, want)
	}
	if r.LeftOut != 2 || !reflect.DeepEqual(r.LeftOutNotes, []LeftOutNote{{"old-results.md", "example results"}, {"old-rule.md", "replaced"}}) || r.SkippedSuperseded != 1 {
		t.Fatalf("left out = %d %+v, superseded %d", r.LeftOut, r.LeftOutNotes, r.SkippedSuperseded)
	}
	if f := findings(r, FindingLeftOutRule)[0]; f.ProposedLine != "- [Deploy rule](deploy-rule.md) — Example deploys run on weekdays" || !strings.Contains(strings.Join(f.Evidence, "\n"), "person_decision") {
		t.Fatalf("rule finding = %+v", f)
	}
}
