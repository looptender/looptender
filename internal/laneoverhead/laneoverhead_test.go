package laneoverhead

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)

func n(v int64) *int64 { return &v }

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func att(id, assignment string, rev int, lane, assigned, kind, outcome string, start, end int, in, out int64) Attempt {
	return Attempt{ID: id, Assignment: assignment, Revision: rev, Lane: lane, AssignedLane: assigned, Kind: kind, Outcome: outcome, Started: at(start), Ended: at(end), Tokens: Tokens{Input: n(in), Output: n(out)}}
}

// fixture is a fictional workload: a docs assignment whose first revision is
// rejected in review and reworked, and a preview assignment with a redundant
// retry, repeated work after acceptance and a lane working it uninvited.
func fixture() Export {
	retry := att("w-preview-2", "preview", 1, "lane-preview", "lane-preview", "work", "accepted", 50, 60, 300, 30)
	retry.RetryOf = "w-preview-1"
	return Export{Version: 1, Workload: "example sprint", From: t0, To: t0.Add(24 * time.Hour), Attempts: []Attempt{
		att("s-docs", "docs", 1, "lane-docs", "lane-docs", "startup", "accepted", 0, 2, 900, 10),
		att("w-docs-1", "docs", 1, "lane-docs", "lane-docs", "work", "accepted", 2, 20, 1000, 100),
		att("r-docs-1", "docs", 1, "lane-review", "lane-docs", "review", "rejected", 21, 25, 400, 40),
		att("w-docs-2", "docs", 2, "lane-docs", "lane-docs", "work", "accepted", 26, 40, 800, 80),
		att("r-docs-2", "docs", 2, "lane-review", "lane-docs", "review", "accepted", 41, 45, 400, 40),
		att("s-preview", "preview", 1, "lane-preview", "lane-preview", "startup", "accepted", 0, 2, 900, 10),
		att("w-preview-1", "preview", 1, "lane-preview", "lane-preview", "work", "accepted", 2, 30, 1200, 120),
		retry,
		att("w-preview-3", "preview", 1, "lane-preview", "lane-preview", "work", "accepted", 61, 70, 500, 50),
		att("w-preview-x", "preview", 1, "lane-stray", "lane-preview", "work", "accepted", 3, 29, 1100, 110),
		att("h-preview", "preview", 1, "lane-preview", "lane-preview", "handoff", "accepted", 71, 72, 200, 20),
	}}
}

func category(r Report, name string) Category {
	for _, c := range r.Categories {
		if c.Name == name {
			return c
		}
	}
	return Category{}
}

func assignment(r Report, id string) Assignment {
	for _, a := range r.Assignments {
		if a.ID == id {
			return a
		}
	}
	return Assignment{}
}

func TestAttributeCategories(t *testing.T) {
	r := Attribute(fixture())
	if r.Status != "attributed" || r.Attempts != 11 || r.Accepted != 2 {
		t.Fatalf("%+v", r)
	}
	for id, want := range map[string]string{
		"s-docs": Startup, "w-docs-1": Work, "r-docs-1": Review, "w-docs-2": Work,
		"w-preview-1": Work, "w-preview-2": RedundantRetry, "w-preview-3": RedundantAfterAccept,
		"w-preview-x": DuplicateAssignment, "h-preview": Handoff,
	} {
		if got := r.CategoryOf(id); got != want {
			t.Errorf("%s: got %q want %q", id, got, want)
		}
	}
	for name, want := range map[string]Category{
		Startup:              {Name: Startup, Attempts: 2, AttemptsWithTokens: 2, RecordedTokens: 1820},
		Review:               {Name: Review, Attempts: 2, AttemptsWithTokens: 2, RecordedTokens: 880},
		Handoff:              {Name: Handoff, Attempts: 1, AttemptsWithTokens: 1, RecordedTokens: 220},
		RedundantRetry:       {Name: RedundantRetry, Avoidable: true, Attempts: 1, AttemptsWithTokens: 1, RecordedTokens: 330},
		RedundantAfterAccept: {Name: RedundantAfterAccept, Avoidable: true, Attempts: 1, AttemptsWithTokens: 1, RecordedTokens: 550},
		DuplicateAssignment:  {Name: DuplicateAssignment, Avoidable: true, Attempts: 1, AttemptsWithTokens: 1, RecordedTokens: 1210},
	} {
		if got := category(r, name); got != want {
			t.Errorf("%s: got %+v want %+v", name, got, want)
		}
	}
	if len(r.Categories) != len(categoryOrder) {
		t.Fatalf("categories %d", len(r.Categories))
	}
}

func TestAttributeQualityAndRework(t *testing.T) {
	r := Attribute(fixture())
	docs := assignment(r, "docs")
	if !docs.Accepted || docs.LatestRevision != 2 || docs.Rejected != 1 || docs.ReworkAttempts != 1 || docs.ReworkTokens != 880 || docs.Unknown != 0 {
		t.Fatalf("docs %+v", docs)
	}
	// Acceptance of revision 1 work does not count: only the latest
	// revision's acceptance sets latency, from the first attempt's start.
	if docs.LatencySeconds == nil || *docs.LatencySeconds != 45*60 {
		t.Fatalf("docs latency %v", docs.LatencySeconds)
	}
	preview := assignment(r, "preview")
	if !preview.Accepted || preview.ReworkAttempts != 0 || preview.LatencySeconds == nil || *preview.LatencySeconds != 29*60 {
		t.Fatalf("preview %+v", preview)
	}
}

// The structured evidence cannot always tell waste from useful work; those
// attempts stay unresolved rather than being counted as avoidable.
func TestAttributeLeavesAmbiguityUnresolved(t *testing.T) {
	x := fixture()
	// Retry of an unknown outcome: the earlier attempt may or may not have
	// finished, so the retry is neither redundant nor necessary.
	x.Attempts[6].Outcome = "unknown"
	r := Attribute(x)
	if got := r.CategoryOf("w-preview-2"); got != UnresolvedRetry {
		t.Fatalf("retry after unknown: %q", got)
	}
	if assignment(r, "preview").Unknown != 1 {
		t.Fatal("unknown outcome not counted")
	}

	// No recorded owner and two lanes on one revision: unresolved, not
	// duplicate.
	x = fixture()
	for i := range x.Attempts {
		if x.Attempts[i].Assignment == "preview" {
			x.Attempts[i].AssignedLane = ""
		}
	}
	r = Attribute(x)
	if got := r.CategoryOf("w-preview-x"); got != UnresolvedOwnership {
		t.Fatalf("unrecorded owner: %q", got)
	}
	if got := r.CategoryOf("w-preview-1"); got != UnresolvedOwnership {
		t.Fatalf("unrecorded owner, owner lane: %q", got)
	}

	// A coordinator's explicit parallel declaration is not a duplicate.
	x = fixture()
	x.Attempts[9].DeclaredParallel = true
	if got := Attribute(x).CategoryOf("w-preview-x"); got != DeclaredParallel {
		t.Fatalf("declared parallel: %q", got)
	}

	// Work accepted by its lane but rejected in review is reopened: a retry
	// of it is rework, not a redundant retry, and neither is further work.
	x = fixture()
	again := att("w-docs-1b", "docs", 1, "lane-docs", "lane-docs", "work", "accepted", 25, 26, 10, 1)
	again.RetryOf = "w-docs-1"
	x.Attempts = append(x.Attempts, again, att("w-docs-1c", "docs", 1, "lane-docs", "lane-docs", "work", "failed", 25, 26, 10, 1))
	r = Attribute(x)
	if got := r.CategoryOf("w-docs-1b"); got != Retry {
		t.Fatalf("retry after rejected review: %q", got)
	}
	if got := r.CategoryOf("w-docs-1c"); got != Work {
		t.Fatalf("work after rejected review: %q", got)
	}

	// A retry of a failed attempt is necessary rework, not redundant.
	x = fixture()
	x.Attempts[6].Outcome = "failed"
	r = Attribute(x)
	if got := r.CategoryOf("w-preview-2"); got != Retry {
		t.Fatalf("retry after failure: %q", got)
	}
	if p := assignment(r, "preview"); p.ReworkAttempts != 1 || p.Rejected != 1 {
		t.Fatalf("preview %+v", p)
	}
}

func TestAttributeMissingCountersAreUnknown(t *testing.T) {
	x := fixture()
	x.Attempts[0].Tokens.Output = nil
	r := Attribute(x)
	c := category(r, Startup)
	if c.Attempts != 2 || c.AttemptsWithTokens != 1 || c.RecordedTokens != 910 {
		t.Fatalf("%+v", c)
	}
	if d := assignment(r, "docs"); d.AttemptsWithTokens != d.Attempts-1 {
		t.Fatalf("%+v", d)
	}
}

func TestAttributeRefusesInvalidExports(t *testing.T) {
	for name, mutate := range map[string]func(*Export){
		"version":            func(x *Export) { x.Version = 2 },
		"workload":           func(x *Export) { x.Workload = "/private/path" },
		"period":             func(x *Export) { x.To = x.From },
		"empty":              func(x *Export) { x.Attempts = nil },
		"repeated id":        func(x *Export) { x.Attempts[1].ID = "s-docs" },
		"kind":               func(x *Export) { x.Attempts[1].Kind = "chat" },
		"outcome":            func(x *Export) { x.Attempts[1].Outcome = "done" },
		"revision":           func(x *Export) { x.Attempts[1].Revision = 0 },
		"outside period":     func(x *Export) { x.Attempts[1].Ended = x.To.Add(time.Minute) },
		"reversed":           func(x *Export) { x.Attempts[1].Ended = x.Attempts[1].Started.Add(-time.Minute) },
		"negative":           func(x *Export) { x.Attempts[1].Tokens.Input = n(-1) },
		"overflow":           func(x *Export) { x.Attempts[1].Tokens.Input = n(MaxCounter + 1) },
		"missing":            func(x *Export) { x.Version = 0 },
		"ownership conflict": func(x *Export) { x.Attempts[3].AssignedLane = "lane-review" },
		"ownership missing":  func(x *Export) { x.Attempts[3].AssignedLane = "" },
		"retry startup":      func(x *Export) { x.Attempts[7].RetryOf = "s-preview" },
		"retry missing":      func(x *Export) { x.Attempts[7].RetryOf = "nope" },
		"retry other rev":    func(x *Export) { x.Attempts[3].RetryOf = "w-docs-1" },
		"retry forward":      func(x *Export) { x.Attempts[6].RetryOf = "w-preview-3" },
		"too many": func(x *Export) {
			for len(x.Attempts) <= MaxAttempts {
				a := x.Attempts[0]
				a.ID = "s-" + time.Duration(len(x.Attempts)).String()
				x.Attempts = append(x.Attempts, a)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := fixture()
			mutate(&x)
			r := Attribute(x)
			if r.Status == "attributed" || len(r.Categories) != 0 || len(r.Assignments) != 0 {
				t.Fatalf("accepted: %+v", r)
			}
		})
	}
}

// without returns the fixture with the named attempts removed.
func without(ids ...string) Export {
	x := fixture()
	drop := map[string]bool{}
	for _, id := range ids {
		drop[id] = true
	}
	kept := x.Attempts[:0]
	for _, a := range x.Attempts {
		if !drop[a.ID] {
			kept = append(kept, a)
		}
	}
	x.Attempts = kept
	return x
}

func TestCompare(t *testing.T) {
	same := Compare(fixture(), fixture())
	if same.Status != "difference recorded" || same.RecordedTokenDelta == nil || *same.RecordedTokenDelta != 0 || same.LatencyDeltaSeconds == nil || *same.LatencyDeltaSeconds != 0 {
		t.Fatalf("same %+v", same)
	}

	// Dropping the repeated and misassigned work keeps both acceptances.
	c := Compare(fixture(), without("w-preview-2", "w-preview-3", "w-preview-x"))
	if c.Status != "difference recorded" || c.RecordedTokenDelta == nil || *c.RecordedTokenDelta != -(330+550+1210) || c.AcceptedDelta != 0 {
		t.Fatalf("trimmed %+v", c)
	}

	// Fewer tokens with lost work is not an improvement: the docs
	// assignment loses its accepted second revision.
	lost := Compare(fixture(), without("w-docs-2", "r-docs-2"))
	if lost.Status != "useful work lost" || lost.RecordedTokenDelta != nil || lost.AcceptedDelta != -1 {
		t.Fatalf("lost %+v", lost)
	}

	// More rework is a quality regression even when acceptance holds.
	worse := fixture()
	worse.Attempts[6].Outcome = "failed"
	q := Compare(fixture(), worse)
	if q.Status != "quality regressed" || q.RecordedTokenDelta != nil || q.ReworkAttemptDelta != 1 {
		t.Fatalf("worse %+v", q)
	}

	other := fixture()
	other.Workload = "another sprint"
	if c := Compare(fixture(), other); c.Status != "not comparable" || c.RecordedTokenDelta != nil {
		t.Fatalf("other %+v", c)
	}
	extra := fixture()
	extra.Attempts = append(extra.Attempts, att("w-extra", "extra", 1, "lane-docs", "lane-docs", "work", "accepted", 80, 90, 1, 1))
	if c := Compare(fixture(), extra); c.Status != "not comparable" {
		t.Fatalf("extra %+v", c)
	}
	bad := fixture()
	bad.Version = 0
	if c := Compare(fixture(), bad); c.Status != "not comparable" {
		t.Fatalf("bad %+v", c)
	}

	partial := fixture()
	partial.Attempts[1].Tokens.Input = nil
	if c := Compare(fixture(), partial); c.Status != "incomplete token coverage" || c.RecordedTokenDelta != nil {
		t.Fatalf("partial %+v", c)
	}
}

func TestReviewDecidesAcceptance(t *testing.T) {
	// A later rejecting review overrides an earlier accepting one.
	x := fixture()
	x.Attempts = append(x.Attempts, att("r-docs-3", "docs", 2, "lane-review", "lane-docs", "review", "rejected", 46, 47, 1, 1))
	if d := assignment(Attribute(x), "docs"); d.Accepted || d.LatencySeconds != nil {
		t.Fatalf("rejected last review: %+v", d)
	}
	// And a later accepting review settles it again, timed from its end.
	x.Attempts = append(x.Attempts, att("r-docs-4", "docs", 2, "lane-review", "lane-docs", "review", "accepted", 48, 50, 1, 1))
	if d := assignment(Attribute(x), "docs"); !d.Accepted || d.LatencySeconds == nil || *d.LatencySeconds != 50*60 {
		t.Fatalf("accepted last review: %+v", d)
	}
}

func TestZeroLengthWorkIsNotItsOwnRepeat(t *testing.T) {
	x := Export{Version: 1, Workload: "example sprint", From: t0, To: t0.Add(time.Hour), Attempts: []Attempt{
		att("w-1", "docs", 1, "lane-docs", "lane-docs", "work", "accepted", 5, 5, 1, 1),
	}}
	if got := Attribute(x).CategoryOf("w-1"); got != Work {
		t.Fatalf("got %q", got)
	}
}

func TestCompareGatesEachAssignmentAndUnknowns(t *testing.T) {
	// The baseline accepts preview only; the candidate accepts docs only.
	// The count of acceptances matches, but preview's work was lost.
	base := without("r-docs-2")
	base.Attempts = append(base.Attempts, att("r-docs-2", "docs", 2, "lane-review", "lane-docs", "review", "rejected", 41, 45, 400, 40))
	cand := fixture()
	for i := range cand.Attempts {
		if cand.Attempts[i].Assignment == "preview" && cand.Attempts[i].Kind == "work" {
			cand.Attempts[i].Outcome = "unknown"
			cand.Attempts[i].RetryOf = ""
		}
	}
	if c := Compare(base, cand); c.Status != "useful work lost" || c.RecordedTokenDelta != nil {
		t.Fatalf("moved acceptance: %+v", c.Status)
	}

	// A failure relabelled unknown is not a pass.
	b := fixture()
	b.Attempts = append(b.Attempts, att("w-extra", "docs", 1, "lane-docs", "lane-docs", "work", "failed", 3, 4, 1, 1))
	u := fixture()
	u.Attempts = append(u.Attempts, att("w-extra", "docs", 1, "lane-docs", "lane-docs", "work", "unknown", 3, 4, 1, 1))
	if c := Compare(b, u); c.Status != "quality regressed" || c.RecordedTokenDelta != nil {
		t.Fatalf("unknown relabel: %+v", c.Status)
	}
}

func TestCompareWithholdsWhenReviewIsDropped(t *testing.T) {
	cand := without("r-docs-1", "r-docs-2")
	c := Compare(fixture(), cand)
	if c.Status != "quality regressed" || c.RecordedTokenDelta != nil {
		t.Fatalf("dropped review: %s %v", c.Status, c.Reasons)
	}
	if a := assignment(c.Baseline, "docs"); a.AcceptedBy != "review" {
		t.Fatalf("baseline %+v", a)
	}
	if a := assignment(c.Candidate, "docs"); !a.Accepted || a.AcceptedBy != "work" {
		t.Fatalf("candidate %+v", a)
	}
	// Unreviewed in both is comparable.
	if c := Compare(cand, cand); c.Status != "difference recorded" {
		t.Fatalf("unreviewed both: %s", c.Status)
	}
}
