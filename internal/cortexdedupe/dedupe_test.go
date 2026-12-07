package cortexdedupe

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexrecords"
)

func note(path, typ, name, description string) Item {
	content := fmt.Sprintf("---\nname: %s\ndescription: %s\nmetadata:\n  type: %s\n---\nbody\n", name, description, typ)
	it, ok := NoteItem(path, []byte(content))
	if !ok {
		panic("fixture note has no description")
	}
	return it
}

func record(id string, kind cortexrecords.RecordKind, claim string, observed string, supersedes ...string) cortexrecords.EvaluatedRecord {
	at, _ := time.Parse(time.RFC3339, observed)
	return cortexrecords.EvaluatedRecord{Record: cortexrecords.Record{
		SchemaVersion: 1,
		ID:            id,
		Kind:          kind,
		Scope:         "example/project",
		Claim:         claim,
		Status:        cortexrecords.StatusActive,
		ObservedAt:    at,
		Provenance:    cortexrecords.Provenance{Kind: cortexrecords.ProvenanceAgentClaim, SourceRef: "example-source:" + id},
		Supersedes:    supersedes,
	}, RelativePath: "records.md"}
}

func pairIDs(r Report) []string {
	var out []string
	for _, p := range r.Pairs {
		out = append(out, p.First.ID+"|"+p.Second.ID)
	}
	return out
}

func TestTrueDuplicateNotesAreProposedWithNewerSurvivor(t *testing.T) {
	items := []Item{
		note("invoice-rounding.md", "feedback", "invoice-rounding", "example owner 2030-01-02: round invoice totals to whole cents in the billing export"),
		note("billing-rounding.md", "feedback", "billing-rounding", "example owner 2030-01-05: round invoice totals to whole cents in billing export"),
		note("release-notes.md", "feedback", "release-notes", "example owner: release notes list every user-visible change"),
	}
	r := Find(items, DefaultThreshold)
	if got := pairIDs(r); len(got) != 1 || got[0] != "billing-rounding.md|invoice-rounding.md" {
		t.Fatalf("pairs = %v", got)
	}
	p := r.Pairs[0]
	if p.SuggestedSurvivor != "billing-rounding.md" || p.Reason != "newer" || p.Suggested.Supersedes[0] != "invoice-rounding.md" {
		t.Fatalf("survivor = %+v", p)
	}
	if !strings.HasPrefix(p.File, ProposalPrefix) || !strings.HasSuffix(p.File, ".json") || r.ByKind["note:feedback"].Pairs != 1 || r.ByKind["note:feedback"].Items != 3 {
		t.Fatalf("report = %+v", r)
	}
}

func TestNearMissWithSameWordsAndDifferentDecisionIsNotProposed(t *testing.T) {
	cases := [][2]string{
		{"use the shared cache for example builds in every lane", "do not use the shared cache for example builds in every lane"},
		{"enable nightly example report emails for the team", "disable nightly example report emails for the team"},
		{"keep example preview builds for 30 days after merge", "keep example preview builds for 60 days after merge"},
	}
	for _, c := range cases {
		items := []Item{
			note("a.md", "project", "example-a", c[0]),
			note("b.md", "project", "example-b", c[1]),
		}
		r := Find(items, 0.5)
		if len(r.Pairs) != 0 || r.SkippedNearMiss != 1 {
			t.Fatalf("%q vs %q: pairs=%v nearMiss=%d", c[0], c[1], pairIDs(r), r.SkippedNearMiss)
		}
	}
}

func TestPinnedWordFormsAreNeverProposed(t *testing.T) {
	cases := []string{
		"example lane is authorised to merge docs pull requests",
		"example release is held until the docs page lands",
		"example owner signed off the staging deploy",
		"example owner gave sign-off on the staging deploy",
		"example lane has permission to rerun failed example jobs",
	}
	for _, c := range cases {
		items := []Item{
			note("a.md", "project", "example-a", c),
			note("b.md", "project", "example-b", c+" today"),
		}
		if r := Find(items, DefaultThreshold); len(r.Pairs) != 0 || r.SkippedPinned != 2 {
			t.Fatalf("%q: pairs=%v pinned=%d", c, pairIDs(r), r.SkippedPinned)
		}
	}
}

func TestOneWordSwapOfTheDecidingTermIsANearMiss(t *testing.T) {
	cases := [][2]string{
		{"owner prefers sonnet for example docs lanes", "owner prefers opus for example docs lanes"},
		{"run the nightly example backup on weekdays", "run the nightly example backup on weekends"},
		{"rebase example branches before merge", "rebase example branches after merge"},
		{"example tests are required for docs changes", "example tests are optional for docs changes"},
		{"example panel uses the dark theme by default", "example panel uses the light theme by default"},
	}
	for _, c := range cases {
		items := []Item{
			note("a.md", "project", "example-a", c[0]),
			note("b.md", "project", "example-b", c[1]),
		}
		if r := Find(items, DefaultThreshold); len(r.Pairs) != 0 || r.SkippedNearMiss != 1 {
			t.Fatalf("%q vs %q: pairs=%v nearMiss=%d", c[0], c[1], pairIDs(r), r.SkippedNearMiss)
		}
	}
}

func TestPinnedKindsAreNeverProposed(t *testing.T) {
	records := []cortexrecords.EvaluatedRecord{
		record("hold-a", cortexrecords.KindControlNote, "example release waits for the docs page", "2030-01-01T00:00:00Z"),
		record("hold-b", cortexrecords.KindControlNote, "example release waits for the docs page", "2030-01-02T00:00:00Z"),
		record("authority-a", cortexrecords.KindPersonDecision, "example lane has authority to merge docs pull requests", "2030-01-01T00:00:00Z"),
		record("authority-b", cortexrecords.KindPersonDecision, "example lane has authority to merge docs pull requests", "2030-01-02T00:00:00Z"),
	}
	items := append(RecordItems(records),
		note("approval-a.md", "project", "approval-a", "example owner approved the staging deploy"),
		note("approval-b.md", "project", "approval-b", "example owner approved the staging deploy"),
	)
	r := Find(items, DefaultThreshold)
	if len(r.Pairs) != 0 || r.SkippedPinned != 6 {
		t.Fatalf("pairs=%v pinned=%d", pairIDs(r), r.SkippedPinned)
	}
}

func TestExistingSupersessionChainIsNotProposed(t *testing.T) {
	records := []cortexrecords.EvaluatedRecord{
		record("cache-v1", cortexrecords.KindFact, "example builds share one cache directory across lanes", "2030-01-01T00:00:00Z"),
		record("cache-v2", cortexrecords.KindFact, "example builds share one cache directory across all lanes", "2030-01-02T00:00:00Z", "cache-v1"),
		record("cache-v3", cortexrecords.KindFact, "example builds share one cache directory across lanes now", "2030-01-03T00:00:00Z", "cache-v2"),
	}
	items := RecordItems(records)
	if items[0].Chain == "" || items[0].Chain != items[2].Chain {
		t.Fatalf("chains = %q %q", items[0].Chain, items[2].Chain)
	}
	r := Find(items, DefaultThreshold)
	if len(r.Pairs) != 0 || r.SkippedSameChain != 3 {
		t.Fatalf("pairs=%v sameChain=%d", pairIDs(r), r.SkippedSameChain)
	}
	records[1].AssertedSupersededBy = []string{"cache-v3"}
	if r := Find(RecordItems(records), DefaultThreshold); r.SkippedSuperseded != 1 || len(r.Pairs) != 0 {
		t.Fatalf("superseded = %+v", r)
	}
}

func TestRecordsNeedSameKindScopeAndOverlappingAppliesTo(t *testing.T) {
	a := record("fact-a", cortexrecords.KindFact, "example dashboards refresh usage every ten minutes", "2030-01-01T00:00:00Z")
	b := record("fact-b", cortexrecords.KindFact, "example dashboards refresh usage every ten minutes", "2030-01-02T00:00:00Z")
	c := record("artifact-c", cortexrecords.KindWorkArtifact, "example dashboards refresh usage every ten minutes", "2030-01-02T00:00:00Z")
	b.Provenance.VerbatimStatement = "example words"
	r := Find(RecordItems([]cortexrecords.EvaluatedRecord{a, b, c}), DefaultThreshold)
	if got := pairIDs(r); len(got) != 1 || got[0] != "fact-a|fact-b" || r.Pairs[0].SuggestedSurvivor != "fact-b" || r.Pairs[0].Reason != "more_provenance" {
		t.Fatalf("pairs = %v %+v", got, r.Pairs)
	}
	a.AppliesTo, b.AppliesTo = []string{"example/web"}, []string{"example/api"}
	if r := Find(RecordItems([]cortexrecords.EvaluatedRecord{a, b}), DefaultThreshold); len(r.Pairs) != 0 || r.SkippedScope != 1 {
		t.Fatalf("disjoint appliesTo: %+v", r)
	}
}

func TestProposalJSONCarriesBothIDsScoreAndSuggestedLink(t *testing.T) {
	items := []Item{
		note("x.md", "user", "x", "example person prefers short status lines"),
		note("y.md", "user", "y", "example person prefers short status lines"),
	}
	r := Find(items, DefaultThreshold)
	var got map[string]any
	if err := json.Unmarshal(ProposalJSON(r.Pairs[0], r.Threshold), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"first", "second", "score", "suggestedSurvivor", "suggestedSupersedes", "runtimeAuthority"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("missing %s in %v", k, got)
		}
	}
	if got["runtimeAuthority"] != "none" || got["type"] != "dedupe_proposal" {
		t.Fatalf("proposal = %v", got)
	}
}

func TestThousandRecordsStayFast(t *testing.T) {
	items := make([]Item, 0, 1000)
	for i := 0; i < 1000; i++ {
		items = append(items, note(fmt.Sprintf("n%04d.md", i), "project", fmt.Sprintf("n%d", i),
			fmt.Sprintf("example topic%d covers area%d with detail%d and owner%d note", i%97, i%89, i, i%13)))
	}
	start := time.Now()
	r := Find(items, DefaultThreshold)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("1000 items took %s", elapsed)
	}
	if r.Items != 1000 {
		t.Fatalf("items = %d", r.Items)
	}
}

func BenchmarkFindThousand(b *testing.B) {
	items := make([]Item, 0, 1000)
	for i := 0; i < 1000; i++ {
		items = append(items, note(fmt.Sprintf("n%04d.md", i), "project", fmt.Sprintf("n%d", i),
			fmt.Sprintf("example topic%d covers area%d with detail%d and owner%d note", i%97, i%89, i, i%13)))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Find(items, DefaultThreshold)
	}
}
