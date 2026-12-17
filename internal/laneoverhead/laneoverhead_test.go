package laneoverhead

import (
	"strconv"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)

func n(v int64) *int64 { return &v }

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func att(id, assignment string, rev int, lane, assigned, kind, outcome string, start, end int, in, out int64) Attempt {
	return Attempt{ID: id, Assignment: assignment, Revision: rev, Lane: lane, AssignedLane: assigned, Kind: kind, Outcome: outcome, Started: at(start), Ended: at(end), Tokens: Tokens{Input: n(in), Output: n(out)}}
}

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
	if docs.LatencySeconds == nil || *docs.LatencySeconds != 45*60 {
		t.Fatalf("docs latency %v", docs.LatencySeconds)
	}
	preview := assignment(r, "preview")
	if !preview.Accepted || preview.ReworkAttempts != 0 || preview.LatencySeconds == nil || *preview.LatencySeconds != 29*60 {
		t.Fatalf("preview %+v", preview)
	}
}

func TestAttributeLeavesAmbiguityUnresolved(t *testing.T) {
	x := fixture()
	x.Attempts[6].Outcome = "unknown"
	r := Attribute(x)
	if got := r.CategoryOf("w-preview-2"); got != UnresolvedRetry {
		t.Fatalf("retry after unknown: %q", got)
	}
	if assignment(r, "preview").Unknown != 1 {
		t.Fatal("unknown outcome not counted")
	}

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

	x = fixture()
	x.Attempts[9].DeclaredParallel = true
	if got := Attribute(x).CategoryOf("w-preview-x"); got != DeclaredParallel {
		t.Fatalf("declared parallel: %q", got)
	}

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

	c := Compare(fixture(), without("w-preview-2", "w-preview-3", "w-preview-x"))
	if c.Status != "difference recorded" || c.RecordedTokenDelta == nil || *c.RecordedTokenDelta != -(330+550+1210) || c.AcceptedDelta != 0 {
		t.Fatalf("trimmed %+v", c)
	}

	lost := Compare(fixture(), without("w-docs-2", "r-docs-2"))
	if lost.Status != "useful work lost" || lost.RecordedTokenDelta != nil || lost.AcceptedDelta != -1 {
		t.Fatalf("lost %+v", lost)
	}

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
	x := fixture()
	x.Attempts = append(x.Attempts, att("r-docs-3", "docs", 2, "lane-review", "lane-docs", "review", "rejected", 46, 47, 1, 1))
	if d := assignment(Attribute(x), "docs"); d.Accepted || d.LatencySeconds != nil {
		t.Fatalf("rejected last review: %+v", d)
	}
	x.Attempts = append(x.Attempts, att("r-docs-4", "docs", 2, "lane-review", "lane-docs", "review", "accepted", 48, 50, 1, 1))
	if d := assignment(Attribute(x), "docs"); !d.Accepted || d.LatencySeconds == nil || *d.LatencySeconds != 50*60 {
		t.Fatalf("accepted last review: %+v", d)
	}
}

func reviewedWork(outcomes ...string) Export {
	x := Export{Version: 1, Workload: "example sprint", From: t0, To: at(60)}
	x.Attempts = append(x.Attempts, att("original", "docs", 1, "writer", "writer", "work", "accepted", 0, 5, 100, 10))
	for i, outcome := range outcomes {
		id := "review-" + strconv.Itoa(i)
		x.Attempts = append(x.Attempts, att(id, "docs", 1, id, "writer", "review", outcome, 6, 10, 20, 2))
	}
	retry := att("retry", "docs", 1, "writer", "writer", "work", "accepted", 10, 15, 30, 3)
	retry.RetryOf = "original"
	x.Attempts = append(x.Attempts, retry, att("next", "docs", 1, "writer", "writer", "work", "accepted", 16, 20, 40, 4))
	return x
}

func TestReviewOutcomeAtWorkStart(t *testing.T) {
	for _, tc := range []struct {
		name       string
		reviews    []string
		retry      string
		next       string
		acceptedBy string
		rework     int
	}{
		{"no review", nil, RedundantRetry, RedundantAfterAccept, "work", 0},
		{"agreeing reviews", []string{"accepted", "accepted"}, RedundantRetry, RedundantAfterAccept, "review", 0},
		{"rejected", []string{"rejected"}, Retry, Work, "", 1},
		{"failed", []string{"failed"}, Retry, Work, "", 1},
		{"unknown", []string{"unknown"}, UnresolvedRetry, Work, "", 0},
		{"conflicting", []string{"accepted", "rejected"}, UnresolvedRetry, Work, "", 0},
		{"reversed", []string{"rejected", "accepted"}, UnresolvedRetry, Work, "", 0},
		{"unknown tie", []string{"unknown", "accepted"}, UnresolvedRetry, Work, "", 0},
		{"third review", []string{"accepted", "failed", "accepted"}, UnresolvedRetry, Work, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Attribute(reviewedWork(tc.reviews...))
			if r.Status != "attributed" || r.CategoryOf("retry") != tc.retry || r.CategoryOf("next") != tc.next {
				t.Errorf("%s: retry %q, next %q", r.Status, r.CategoryOf("retry"), r.CategoryOf("next"))
			}
			s := assignment(r, "docs")
			if s.AcceptedBy != tc.acceptedBy || s.Accepted != (tc.acceptedBy != "") || (s.LatencySeconds != nil) != s.Accepted {
				t.Errorf("acceptance: %+v", s)
			}
			if s.ReworkAttempts != tc.rework || s.ReworkTokens != int64(tc.rework)*33 {
				t.Errorf("rework: %+v", s)
			}
		})
	}
}

func TestLaterReviewResolvesOnlySubsequentWork(t *testing.T) {
	x := reviewedWork("accepted", "rejected")
	x.Attempts = append(x.Attempts, att("later", "docs", 1, "reviewer", "writer", "review", "accepted", 5, 16, 10, 1))
	r := Attribute(x)
	s := assignment(r, "docs")
	if r.Accepted != 1 || s.AcceptedBy != "review" || s.LatencySeconds == nil || *s.LatencySeconds != 16*60 || s.Rejected != 1 {
		t.Fatalf("later acceptance: %+v", s)
	}
	if r.CategoryOf("retry") != UnresolvedRetry || r.CategoryOf("next") != RedundantAfterAccept {
		t.Fatalf("retry %q, next %q", r.CategoryOf("retry"), r.CategoryOf("next"))
	}
	x.Attempts = append(x.Attempts, att("revision", "docs", 2, "writer", "writer", "work", "accepted", 21, 25, 50, 5))
	r = Attribute(x)
	s = assignment(r, "docs")
	if r.CategoryOf("revision") != Work || s.LatestRevision != 2 || s.AcceptedBy != "work" || s.ReworkAttempts != 1 || s.ReworkTokens != 55 {
		t.Fatalf("new revision: %+v", s)
	}
}

func TestUnknownReviewSupersedesAcceptance(t *testing.T) {
	x := reviewedWork("unknown")
	x.Attempts = append(x.Attempts, att("earlier", "docs", 1, "reviewer", "writer", "review", "accepted", 7, 9, 10, 1))
	r := Attribute(x)
	s := assignment(r, "docs")
	if s.Unknown != 1 || s.Accepted || s.ReworkAttempts != 0 || r.CategoryOf("retry") != UnresolvedRetry || r.CategoryOf("next") != Work {
		t.Fatalf("assignment %+v, retry %q, next %q", s, r.CategoryOf("retry"), r.CategoryOf("next"))
	}
}

func TestCompareConflictingReviews(t *testing.T) {
	base := reviewedWork("accepted", "accepted")
	candidate := reviewedWork("accepted", "rejected")
	for i := range 2 {
		c := Compare(base, candidate)
		if c.Status != "useful work lost" || c.AcceptedDelta != -1 || c.RecordedTokenDelta != nil || c.LatencyDeltaSeconds != nil {
			t.Errorf("order %d: status %q, accepted delta %d, tokens %v, latency %v", i, c.Status, c.AcceptedDelta, c.RecordedTokenDelta, c.LatencyDeltaSeconds)
		}
		if c.ReworkAttemptDelta != 0 || c.RejectedOrFailedDelta != 1 {
			t.Errorf("order %d: rework delta %d, rejected delta %d", i, c.ReworkAttemptDelta, c.RejectedOrFailedDelta)
		}
		candidate.Attempts[1], candidate.Attempts[2] = candidate.Attempts[2], candidate.Attempts[1]
	}
}

func TestReworkUsesCompletedLowerRevisionOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		start  int
		end    int
		rework int
	}{
		{"same start", 0, 10, 0},
		{"before completion", 9, 10, 0},
		{"at completion", 10, 10, 1},
		{"after completion", 11, 10, 1},
		{"instant review at start", 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reject := att("reject", "docs", 1, "reviewer", "writer", "review", "rejected", 0, tc.end, 10, 1)
			accept := att("accept", "docs", 1, "peer", "writer", "review", "accepted", 0, tc.end, 20, 2)
			work := att("revision", "docs", 2, "writer", "writer", "work", "accepted", tc.start, 20, 30, 3)
			a := Export{Version: 1, Workload: "example sprint", From: t0, To: at(60), Attempts: []Attempt{reject, accept, work}}
			b := a
			b.Attempts = []Attempt{work, accept, reject}
			for _, c := range []Comparison{Compare(a, b), Compare(b, a)} {
				s := assignment(c.Baseline, "docs")
				if s.ReworkAttempts != tc.rework || s.ReworkTokens != 33*int64(tc.rework) || s.RecordedTokens != 66 || s.Rejected != 1 || s.AcceptedBy != "work" {
					t.Errorf("baseline: %+v", s)
				}
				if c.Status != "difference recorded" || c.ReworkAttemptDelta != 0 || c.RejectedOrFailedDelta != 0 || c.AcceptedDelta != 0 {
					t.Errorf("status %q, rework delta %d, rejected delta %d, accepted delta %d", c.Status, c.ReworkAttemptDelta, c.RejectedOrFailedDelta, c.AcceptedDelta)
				}
				if c.RecordedTokenDelta == nil || *c.RecordedTokenDelta != 0 || c.LatencyDeltaSeconds == nil || *c.LatencyDeltaSeconds != 0 {
					t.Error("expected zero token and latency differences")
				}
			}
		})
	}
}

func TestReworkIgnoresUnrelatedOutcomes(t *testing.T) {
	r := Attribute(Export{Version: 1, Workload: "example sprint", From: t0, To: at(60), Attempts: []Attempt{
		att("new", "docs", 2, "writer", "writer", "work", "accepted", 10, 15, 30, 3),
		att("other", "preview", 1, "writer", "writer", "work", "failed", 0, 5, 10, 1),
		att("startup", "docs", 1, "writer", "writer", "startup", "failed", 0, 1, 10, 1),
		att("unknown", "docs", 1, "peer", "writer", "review", "unknown", 1, 2, 10, 1),
		att("handoff", "docs", 1, "writer", "writer", "handoff", "rejected", 2, 3, 10, 1),
		att("same", "docs", 2, "writer", "writer", "work", "rejected", 3, 4, 10, 1),
	}})
	s := assignment(r, "docs")
	if s.ReworkAttempts != 0 || s.ReworkTokens != 0 || s.Rejected != 1 || s.Unknown != 1 || s.LatencySeconds == nil || *s.LatencySeconds != 15*60 {
		t.Fatalf("assignment: %+v", s)
	}
}

func TestReworkCountsInterveningRetriesOnce(t *testing.T) {
	older := att("older", "docs", 1, "writer", "writer", "work", "failed", 0, 10, 10, 1)
	original := att("original", "docs", 2, "writer", "writer", "work", "failed", 1, 3, 20, 2)
	early := att("early", "docs", 2, "writer", "writer", "work", "rejected", 4, 6, 30, 3)
	early.RetryOf = original.ID
	late := att("late", "docs", 2, "writer", "writer", "work", "accepted", 10, 12, 40, 4)
	late.RetryOf = early.ID
	next := att("next", "docs", 2, "writer", "writer", "work", "accepted", 13, 15, 50, 5)
	for _, attempts := range [][]Attempt{{older, original, early, late, next}, {original, early, late, next, older}} {
		r := Attribute(Export{Version: 1, Workload: "example sprint", From: t0, To: at(60), Attempts: attempts})
		s := assignment(r, "docs")
		if s.ReworkAttempts != 3 || s.ReworkTokens != 33+44+55 || s.RecordedTokens != 165 || s.Rejected != 3 {
			t.Errorf("rework: %+v", s)
		}
		if r.CategoryOf("original") != Work || r.CategoryOf("early") != Retry || r.CategoryOf("late") != Retry || r.CategoryOf("next") != RedundantAfterAccept {
			t.Errorf("categories: %v", r.categories)
		}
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
	if c := Compare(cand, cand); c.Status != "difference recorded" {
		t.Fatalf("unreviewed both: %s", c.Status)
	}
}
