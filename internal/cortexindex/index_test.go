package cortexindex

import (
	"reflect"
	"strings"
	"testing"
)

func noteFile(path, front string) File {
	return File{Path: path, Content: []byte("---\n" + front + "\nmetadata:\n  type: project\n---\nFictional body.\n")}
}

const fixtureIndex = `# Example memory

- [Invoice rounding](invoice-rounding.md) — round invoice totals to whole cents
- [Deploy window](deploy-window-v1.md) — deploys on weekdays only
- [Release notes](release-notes.md) — where release notes live
- [Invoice rounding again](invoice-rounding.md) — repeated line
- [Staging approval](staging-approval-log.md) — example owner approved staging deploys
- [Cache policy](cache-policy.md) — see also [[cache-exceptions]] and [[queue-limits]]
- [Example site](https://example.com/docs) and [shared rules](/private/example/RULES.md)
- [Invoice refunds](invoice-rounding-exceptions.md) — refunds are not rounded
- [Cache size](cache-size.md) — four directories
- [Billing export](billing-export-cents.md) — same rule, other words
- [Why invoices round](invoice-rounding.md#why) — a section of the same note, not a duplicate line
`

func fixtureFiles() []File {
	return []File{
		{Path: IndexName, Content: []byte(fixtureIndex)},
		noteFile("invoice-rounding.md", "name: invoice-rounding\ndescription: Example owner 2030-01-02: round invoice totals to whole cents in the billing export"),
		noteFile("billing-export-cents.md", "name: billing-export-cents\ndescription: \"Example owner 2030-01-05: Round invoice totals to whole cents, in the billing export\"\nmodified: 2030-01-05T10:00:00Z"),
		noteFile("invoice-rounding-exceptions.md", "name: invoice-rounding-exceptions\ndescription: Invoice totals for refunds are not rounded to whole cents in the billing export"),
		noteFile("archive/invoice-rounding.md", "name: invoice-rounding\ndescription: Earlier wording kept in the archive folder for the example project"),
		noteFile("deploy-window-v1.md", "name: deploy-window-v1\ndescription: Example deploys run on weekdays only"),
		noteFile("deploy-window-v2.md", "name: deploy-window-v2\ndescription: Example deploys run any day except the last day of the month\nsupersedes:\n  - deploy-window-v1.md"),
		noteFile("cache-policy.md", "name: cache-policy\ndescription: Keep 3 cache directories per lane in the example build"),
		noteFile("cache-size.md", "name: cache-size\ndescription: Keep 4 cache directories per lane in the example build"),
		noteFile("cache-exceptions.md", "name: cache-exceptions\ndescription: The nightly example build uses no cache"),
		noteFile("old-cache.md", "name: old-cache\ndescription: An earlier example cache rule\nstatus: superseded"),
		noteFile("deploy-approval-a.md", "name: deploy-approval-a\ndescription: Example owner approved the staging deploy"),
		noteFile("deploy-approval-b.md", "name: deploy-approval-b\ndescription: Example owner approved the staging deploy"),
		{Path: "work-log.md", Content: []byte("# Fictional work log\n\nNo front matter.\n")},
		{Path: "records/cache.md", Content: []byte("# Fictional records\n")},
	}
}

func fixtureInput() Input {
	return Input{
		Index:        []byte(fixtureIndex),
		Files:        fixtureFiles(),
		Supersession: []Supersession{{Path: "cache-size.md", By: []string{"records/cache.md"}, Evidence: "record cache-size-v1 in cache-size.md is superseded by cache-size-v2 in records/cache.md"}},
		Stat: func(rel string) string {
			if rel == "records/cache.md" {
				return TargetPresent
			}
			return TargetMissing
		},
	}
}

func findings(r Report, kind string) []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

func targets(fs []Finding) []string {
	out := []string{}
	for _, f := range fs {
		if f.Target != "" {
			out = append(out, f.Target)
		} else {
			out = append(out, strings.Join(f.Paths, "+"))
		}
	}
	return out
}

func TestCheckFixtureFindings(t *testing.T) {
	r := Check(fixtureInput())

	missing := findings(r, FindingMissingTarget)
	if got, want := targets(missing), []string{"release-notes.md", "staging-approval-log.md", "queue-limits"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing targets = %v, want %v", got, want)
	}
	if missing[0].Action != ActionFixOrRemoveLine || missing[0].Lines[0].Number != 5 {
		t.Fatalf("release-notes finding = %+v", missing[0])
	}
	if !missing[1].Pinned || missing[1].Action != ActionFixLink {
		t.Fatalf("a pinned line must be offered for fixing only: %+v", missing[1])
	}

	dup := findings(r, FindingDuplicateIndexLine)
	if len(dup) != 1 || dup[0].Target != "invoice-rounding.md" || len(dup[0].Lines) != 2 || dup[0].Lines[0].Number != 3 || dup[0].Lines[1].Number != 6 {
		t.Fatalf("duplicate index lines = %+v", dup)
	}

	sup := findings(r, FindingSupersededIndexed)
	if got, want := targets(sup), []string{"cache-size.md", "deploy-window-v1.md"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("superseded still indexed = %v, want %v", got, want)
	}
	for _, f := range sup {
		if f.Action != ActionRepointLine {
			t.Fatalf("superseding note is not indexed, want repoint: %+v", f)
		}
	}
	if sup[1].Survivor != "deploy-window-v2.md" || !strings.Contains(sup[1].Evidence[0], "front matter supersedes: deploy-window-v1.md") {
		t.Fatalf("deploy window evidence = %+v", sup[1])
	}

	un := findings(r, FindingUnindexedNote)
	if got, want := targets(un), []string{"deploy-approval-a.md", "deploy-approval-b.md", "deploy-window-v2.md"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unindexed notes = %v, want %v", got, want)
	}
	if un[2].ProposedLine != "- [Deploy window v2](deploy-window-v2.md) — Example deploys run any day except the last day of the month" {
		t.Fatalf("proposed line = %q", un[2].ProposedLine)
	}

	if got, want := targets(findings(r, FindingSameName)), []string{"archive/invoice-rounding.md+invoice-rounding.md"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("same name = %v, want %v", got, want)
	}
	same := findings(r, FindingSameText)
	if got, want := targets(same), []string{"billing-export-cents.md+invoice-rounding.md"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("same text = %v, want %v", got, want)
	}
	if same[0].Survivor != "billing-export-cents.md" || same[0].Reason != "newer" || same[0].Action != ActionMergeSupersede || len(same[0].Lines) != 4 {
		t.Fatalf("same text proposal = %+v", same[0])
	}

	if r.SkippedPinned != 1 || r.SkippedSuperseded != 1 {
		t.Fatalf("skipped pinned=%d superseded=%d, want 1 and 1", r.SkippedPinned, r.SkippedSuperseded)
	}
	if r.LinksNotChecked != 2 || r.Notes != 12 {
		t.Fatalf("links not checked=%d notes=%d", r.LinksNotChecked, r.Notes)
	}
	total := 0
	for _, k := range FindingKinds {
		total += r.Counts[k]
	}
	if total != len(r.Findings) || r.RuntimeAuthority != "none" {
		t.Fatalf("counts %v do not add up to %d findings", r.Counts, len(r.Findings))
	}
}

func TestCheckLookalikesAreNotDuplicates(t *testing.T) {
	r := Check(fixtureInput())
	for _, f := range r.Findings {
		if f.Kind != FindingSameName && f.Kind != FindingSameText {
			continue
		}
		for _, p := range f.Paths {
			switch p {
			case "invoice-rounding-exceptions.md", "cache-policy.md", "cache-size.md", "deploy-window-v2.md":
				t.Fatalf("%s grouped as a duplicate: %+v", p, f)
			}
		}
	}
}

func TestCheckConsistentFolderHasNoFindings(t *testing.T) {
	index := "- [Invoice rounding](invoice-rounding.md) — whole cents\n- [Invoice refunds](invoice-rounding-exceptions.md) — refunds\n- [Deploy window](deploy-window-v2.md) — see [[deploy-window-v2]]\n"
	r := Check(Input{
		Index: []byte(index),
		Files: []File{
			{Path: IndexName, Content: []byte(index)},
			noteFile("invoice-rounding.md", "name: invoice-rounding\ndescription: Round invoice totals to whole cents"),
			noteFile("invoice-rounding-exceptions.md", "name: invoice-rounding-exceptions\ndescription: Refunds are not rounded to whole cents"),
			noteFile("deploy-window-v1.md", "name: deploy-window-v1\ndescription: Deploys run on weekdays only\nsuperseded_by: deploy-window-v2"),
			noteFile("deploy-window-v2.md", "name: deploy-window-v2\ndescription: Deploys run any day but the last of the month"),
		},
		Stat: func(string) string { return TargetMissing },
	})
	if len(r.Findings) != 0 || r.SkippedSuperseded != 1 {
		t.Fatalf("findings = %+v skipped superseded = %d", r.Findings, r.SkippedSuperseded)
	}
}

func TestProposalFileIsStableAcrossLineMoves(t *testing.T) {
	a := Check(fixtureInput())
	in := fixtureInput()
	in.Index = []byte("\n\n" + fixtureIndex)
	b := Check(in)
	if len(a.Findings) != len(b.Findings) {
		t.Fatalf("finding count changed: %d vs %d", len(a.Findings), len(b.Findings))
	}
	seen := map[string]bool{}
	for i := range a.Findings {
		if a.Findings[i].File != b.Findings[i].File {
			t.Fatalf("proposal name moved with the line: %s vs %s", a.Findings[i].File, b.Findings[i].File)
		}
		if seen[a.Findings[i].File] {
			t.Fatalf("two findings share %s", a.Findings[i].File)
		}
		seen[a.Findings[i].File] = true
	}
	if !strings.Contains(string(ProposalJSON(a.Findings[0])), `"type": "index_proposal"`) {
		t.Fatalf("proposal JSON = %s", ProposalJSON(a.Findings[0]))
	}
}
