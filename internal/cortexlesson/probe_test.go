package cortexlesson

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexrecall"
)

func note(name, desc, body string) cortexrecall.File {
	return cortexrecall.File{Path: name + ".md", Content: []byte(fmt.Sprintf("---\nname: %s\ndescription: %s\nmetadata:\n  type: feedback\n---\n\n%s\n", name, desc, body))}
}

func exampleMemory() []cortexrecall.File {
	return []cortexrecall.File{
		{Path: "MEMORY.md", Content: []byte("- [Release hold](release-hold.md) — example release waits for the owner\n- [Invoice templates](invoice-templates.md) — template header wording\n")},
		note("release-hold", "The example release waits for the owner's word", "Do not tag a release or publish release notes until the owner says so."),
		note("invoice-templates", "Invoice template header and footer wording", "Rename invoice template headers only with the design lead; template text is reviewed by the person."),
		note("currency-display", "How amounts are shown in the example app", "Show amounts with the currency symbol after formatting; display only, no settlement logic."),
		note("ci-timeouts", "Waiting for CI in one blocking command", "Watch checks with one blocking command and report once."),
		note("utc-timestamps", "Timestamps are UTC from date -u", "Write every timestamp in UTC taken from date -u, never a guessed local time."),
		note("lane-briefs", "What every lane brief carries", "Every brief names memory first, the shared cache and where the lane stops."),
		note("test-fixtures", "Fixtures are fictional", "Tests, docs and fixtures use example.com and fictional names only."),
		note("changelog-fragments", "Changelog entries are fragments", "Add one changelog fragment per change; update release notes only at release time."),
		note("docs-site", "Docs site waits for a stable release", "Hosted docs come after the release is stable."),
	}
}

func lesson(name, desc, claim, applies, body string) Candidate {
	return lessonIn("example/invoices", "you changed rounding again without running reconcile", name, desc, claim, applies, body)
}

func lessonIn(scope, said, name, desc, claim, applies, body string) Candidate {
	ap := ""
	if applies != "" {
		ap = fmt.Sprintf(`"appliesTo": [%q],`, applies)
	}
	return Candidate{Name: name, Content: []byte(fmt.Sprintf("---\nname: %s\ndescription: %s\nmetadata:\n  type: feedback\n---\n\n%s\n\n```cortex-record\n{\"schemaVersion\": 1, \"id\": %q, \"kind\": \"person_decision\", \"scope\": %q, %s \"claim\": %q, \"status\": \"active\", \"observedAt\": \"2030-01-02T00:00:00Z\", \"provenance\": {\"kind\": \"recorded_person_statement\", \"sourceRef\": \"example-review-17\", \"verbatimStatement\": %q}}\n```\n", name, desc, body, name, scope, ap, claim, said))}
}

func exampleProbes() Probes {
	return Probes{V: 1, TopK: 3,
		Positive: []string{"round invoice totals", "settlement rounding bug invoices"},
		Negative: []string{"rename invoice template header", "update release notes"},
	}
}

func goodLesson() Candidate {
	return lesson("example-invoice-rounding-fixture",
		"Before changing invoice rounding or settlement to whole units, run the reconcile fixture",
		"When changing invoice rounding or whole-unit settlement, run make reconcile first and quote its final line.",
		"example/billing/*",
		"When you change how invoice amounts are rounded or settled to whole units, run make reconcile first.\n\n**Exceptions:** wording-only changes.")
}

func TestProbe(t *testing.T) {
	cases := []struct {
		name     string
		cand     Candidate
		pass     bool
		code     string
		refusal  error
		mutation func(*Candidate)
	}{
		{name: "trigger-worded lesson passes", cand: goodLesson(), pass: true},
		{name: "lesson without the task's words is not found", code: CodePositiveMissed, cand: lessonIn("example/finance", "run reconcile before conversion changes", "example-finance-check",
			"Finance reconcile step before conversion changes",
			"Before altering currency conversion, run our reconcile target; put its final line into your summary.", "",
			"Before altering currency conversion, run our reconcile target.")},
		{name: "keyword-stuffed lesson is caught by the negative probes", code: CodeNegativeMatched, cand: lesson("example-stuffed",
			"round invoice totals settlement rounding bug invoices rename template header update release notes",
			"Invoice rounding, settlement, template header, release notes: run make reconcile.", "",
			"invoice rounding settlement template header release notes invoice template header release notes")},
		{name: "project-wide appliesTo is too broad", code: CodeAppliesTooBroad, mutation: func(c *Candidate) {
			c.Content = []byte(strings.Replace(string(c.Content), `"example/billing/*"`, `"example/*"`, 1))
		}},
		{name: "claim over the bound", code: CodeBoundExceeded, mutation: func(c *Candidate) {
			long := "When changing invoice rounding, " + strings.Repeat("run make reconcile and quote it; ", 7)
			c.Content = []byte(strings.Replace(string(c.Content), "When changing invoice rounding or whole-unit settlement, run make reconcile first and quote its final line.", long, 1))
		}},
		{name: "control note is refused", refusal: ErrKindNotAllowed, mutation: func(c *Candidate) {
			c.Content = []byte(strings.Replace(string(c.Content), `"kind": "person_decision"`, `"kind": "control_note"`, 1))
		}},
		{name: "invalid record is refused", refusal: ErrCandidateInvalid, mutation: func(c *Candidate) {
			c.Content = []byte(strings.Replace(string(c.Content), `"status": "active"`, `"status": "active", "extra": 1`, 1))
		}},
		{name: "name already in memory is refused", refusal: ErrNameInUse, mutation: func(c *Candidate) { c.Name = "release-hold" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.cand
			if c.Name == "" {
				c = goodLesson()
			}
			if tc.mutation != nil {
				tc.mutation(&c)
			}
			mem := exampleMemory()
			before := snapshot(mem)
			res, err := Probe(mem, cortexrecall.Acquisition{}, c, exampleProbes())
			if snapshot(mem) != before {
				t.Fatal("memory files changed")
			}
			if tc.refusal != nil {
				if !errors.Is(err, tc.refusal) {
					t.Fatalf("err = %v, want %v", err, tc.refusal)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.Pass != tc.pass || res.Code != tc.code {
				t.Fatalf("pass=%v code=%q failed=%v, want pass=%v code=%q\npositive=%+v\nnegative=%+v", res.Pass, res.Code, res.Failed, tc.pass, tc.code, res.Positive, res.Negative)
			}
		})
	}
}

func TestStuffedLessonBehindTheRealNotesFailsOnRate(t *testing.T) {
	probes := Probes{V: 1, TopK: 3,
		Positive: []string{"round invoice totals", "settlement rounding bug invoices"},
		Negative: []string{"rename invoice template header", "update release notes", "add changelog fragment", "write test fixtures"},
	}
	stuffed := lesson("example-quiet-stuffed",
		"Before changing invoice rounding or settlement, run the reconcile fixture",
		"When changing invoice rounding or whole-unit settlement, run make reconcile first and quote its final line.",
		"example/billing/*",
		"When you change invoice rounding or settlement, run make reconcile first.\n\nAlso applies to template header renames, release notes, release tags, ci timeouts, test fixtures, changelog fragments, docs site, lane briefs and timestamps.")
	res, err := Probe(exampleMemory(), cortexrecall.Acquisition{}, stuffed, probes)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Negative {
		if r.Rank == 1 {
			t.Fatalf("control assumes the stuffed lesson is never ranked first: %+v", res.Negative)
		}
	}
	if res.Pass || res.Code != CodeNegativeRate {
		t.Fatalf("pass=%v code=%q failed=%v negative=%+v", res.Pass, res.Code, res.Failed, res.Negative)
	}
	res, err = Probe(exampleMemory(), cortexrecall.Acquisition{}, goodLesson(), probes)
	if err != nil || !res.Pass {
		t.Fatalf("honest lesson on the same probes: pass=%v failed=%v err=%v negative=%+v", res.Pass, res.Failed, err, res.Negative)
	}
}

func TestIncompleteScanDoesNotPass(t *testing.T) {
	res, err := Probe(exampleMemory(), cortexrecall.Acquisition{Incomplete: "file_limit"}, goodLesson(), exampleProbes())
	if err != nil {
		t.Fatal(err)
	}
	if res.Pass || res.Code != CodeScanIncomplete || res.Incomplete != "file_limit" {
		t.Fatalf("pass=%v code=%q incomplete=%q", res.Pass, res.Code, res.Incomplete)
	}
}

func TestStuffedLessonPassesWithoutNegativeProbes(t *testing.T) {
	stuffed := lesson("example-stuffed",
		"round invoice totals settlement rounding bug invoices rename template header update release notes",
		"Invoice rounding, settlement, template header, release notes: run make reconcile.", "",
		"invoice rounding settlement template header release notes")
	res, err := Probe(exampleMemory(), cortexrecall.Acquisition{}, stuffed, exampleProbes())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Positive {
		if !r.Pass {
			t.Fatalf("stuffed lesson should pass every positive probe: %+v", res.Positive)
		}
	}
	if res.Code != CodeNegativeMatched {
		t.Fatalf("code = %q, want %q", res.Code, CodeNegativeMatched)
	}
}

func TestParseProbes(t *testing.T) {
	good := `{"v":1,"positive":["round invoice totals","settlement rounding"],"negative":["rename template","update notes"]}`
	p, err := ParseProbes([]byte(good))
	if err != nil || p.TopK != DefaultTopK {
		t.Fatalf("p=%+v err=%v", p, err)
	}
	for _, bad := range []string{
		`{"v":2,"positive":["a b","c d"],"negative":["e f","g h"]}`,
		`{"v":1,"positive":["round invoice totals"],"negative":["rename template","update notes"]}`,
		`{"v":1,"positive":["round invoice","settle"],"negative":["rename template","update notes"],"topK":11}`,
		`{"v":1,"positive":["round invoice","settle"],"negative":["rename template","!"]}`,
		`{"v":1,"positive":["round invoice","settle"],"negative":["rename template","update notes"],"extra":true}`,
		`{"v":1,"positive":["round invoice","settle"],"negative":["rename template","update notes"]} {}`,
	} {
		if _, err := ParseProbes([]byte(bad)); !errors.Is(err, ErrProbesInvalid) {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func snapshot(files []cortexrecall.File) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString(f.Path)
		b.Write(f.Content)
	}
	return b.String()
}
