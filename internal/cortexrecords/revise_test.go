package cortexrecords

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

const reviseRoot = "/private/example/memory"

// reviseRecords is a fictional accepted feedback chain whose source record
// supersedes an older fact. oldClaim is the superseded fact's claim.
func reviseRecords(t *testing.T, oldClaim, outcome string) []Record {
	t.Helper()
	old := feedbackRecord("old-fact", nil)
	old.Claim = oldClaim
	old.Provenance.SourceRef = reviseRoot + "/lane-habits.md#handoff"
	successor := feedbackRecord("new-fact", nil)
	successor.Claim = "Lanes do not hand off for context size;\nautomatic compaction carries the same lane on."
	successor.Supersedes = []string{"old-fact"}
	rs := []Record{old, successor,
		feedbackRecord("obs", &Feedback{Stage: "observation"}),
		feedbackRecord("prop", &Feedback{Stage: "proposal", ObservationID: "obs", SourceIDs: []string{"new-fact"}, Change: "Drop the context-size handoff.", Acceptance: "Baseline hands off; candidate does not."}),
	}
	binding := feedbackItem(t, feedbackEval(t, rs), "prop").Binding
	ev := feedbackRecord("eval", &Feedback{Stage: "evaluation", ProposalID: "prop", ProposalBinding: binding, Coverage: "full", Outcome: "pass", Baseline: "Old sentence present.", Candidate: "Old sentence absent."})
	ev.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run-1"}
	rs = append(rs, ev)
	if outcome == "" {
		return rs
	}
	binding = feedbackItem(t, feedbackEval(t, rs), "eval").Binding
	disp := feedbackRecord("disp", &Feedback{Stage: "disposition", EvaluationID: "eval", EvaluationBinding: binding, Outcome: outcome})
	disp.ObservedAt = time.Date(2026, 1, 2, 23, 30, 0, 0, time.FixedZone("example", -2*3600))
	return append(rs, disp)
}

const staleClaim = "Lanes hand the work on at “about 300k tokens of context”."

func reviseNotes() []MarkdownFile {
	return []MarkdownFile{
		{RelativePath: "lane-habits.md", Content: []byte("---\nname: lane-habits\ndescription: hand off at about 300k tokens of context\n---\n\n# Lane habits\n\nA lane hands off at About 300K\ntokens of   context, measured on 2026-01-01.\n\nOther text.\n")},
		{RelativePath: "MEMORY.md", Content: []byte("- [Lane habits](lane-habits.md) — hand off at **about 300k tokens of context**\n- [Other](other.md) — unrelated\n")},
		{RelativePath: "near-miss.md", Content: []byte("Lanes hand off at about 400k tokens of context.\n")},
		{RelativePath: "fenced.md", Content: []byte("```text\nabout 300k tokens of context\n```\n\n```cortex-record\nabout 300k tokens of context\n```\n")},
	}
}

func revisePlan(t *testing.T, rs []Record, notes []MarkdownFile) RevisionPlan {
	t.Helper()
	return PlanRevisions(feedbackEval(t, rs), notes, reviseRoot)
}

func TestPlanRevisionsProposesSupersessionNotes(t *testing.T) {
	plan := revisePlan(t, reviseRecords(t, staleClaim, "accepted"), reviseNotes())
	want := RevisionCounts{AcceptedProposals: 1, SupersededRecords: 1, Revisions: 2, Notes: 2}
	if plan.Counts != want {
		t.Fatalf("counts = %+v, want %+v", plan.Counts, want)
	}
	got := []string{}
	for _, r := range plan.Revisions {
		got = append(got, r.Note+":"+r.Via)
		if r.SupersededID != "old-fact" || r.SuccessorID != "new-fact" || r.ProposalID != "prop" || r.DispositionID != "disp" || r.Match != "about 300k tokens of context" {
			t.Fatalf("revision = %+v", r)
		}
	}
	if !reflect.DeepEqual(got, []string{"MEMORY.md:scan", "lane-habits.md:source_ref"}) {
		t.Fatalf("revisions = %v", got)
	}
	wantDiff := "--- a/MEMORY.md\n+++ b/MEMORY.md\n@@ -1,1 +1,3 @@\n" +
		" - [Lane habits](lane-habits.md) — hand off at **about 300k tokens of context**\n" +
		"+  > Superseded 2026-01-03 by Cortex record new-fact (disposition disp): Lanes do not hand off for context size; automatic compaction carries the same lane on.\n" +
		"+  > <!-- cortex-revision old=old-fact new=new-fact -->\n" +
		"--- a/lane-habits.md\n+++ b/lane-habits.md\n@@ -9,1 +9,4 @@\n" +
		" tokens of   context, measured on 2026-01-01.\n" +
		"+\n" +
		"+> Superseded 2026-01-03 by Cortex record new-fact (disposition disp): Lanes do not hand off for context size; automatic compaction carries the same lane on.\n" +
		"+> <!-- cortex-revision old=old-fact new=new-fact -->\n"
	if plan.Diff != wantDiff {
		t.Fatalf("diff =\n%s\nwant\n%s", plan.Diff, wantDiff)
	}
	if !strings.HasPrefix(plan.Digest, "sha256:") {
		t.Fatalf("digest = %q", plan.Digest)
	}
	// The old wording stays: the plan only adds lines.
	for _, n := range plan.Notes {
		if !strings.HasPrefix(string(n.After), strings.SplitN(string(n.Before), "\n", 2)[0]) || len(n.After) <= len(n.Before) {
			t.Fatalf("note %s not an addition", n.Note)
		}
	}
	if refs := RevisionSourceRefs(feedbackEval(t, reviseRecords(t, staleClaim, "accepted")), reviseRoot); !reflect.DeepEqual(refs, []string{"lane-habits.md"}) {
		t.Fatalf("source refs = %v", refs)
	}
}

func TestPlanRevisionsIsIdempotentAfterApply(t *testing.T) {
	rs := reviseRecords(t, staleClaim, "accepted")
	plan := revisePlan(t, rs, reviseNotes())
	applied := reviseNotes()
	for i := range applied {
		for _, n := range plan.Notes {
			if n.Note == applied[i].RelativePath {
				applied[i].Content = n.After
			}
		}
	}
	again := revisePlan(t, rs, applied)
	want := RevisionCounts{AcceptedProposals: 1, SupersededRecords: 1, AlreadyNoted: 2}
	if again.Counts != want || again.Diff != "" || again.Digest != "" {
		t.Fatalf("second plan = %+v diff %q", again.Counts, again.Diff)
	}
}

// Controls: the same notes yield nothing without the match, without an
// accepted disposition, or without a supersession edge.
func TestPlanRevisionsControls(t *testing.T) {
	t.Run("wording not in any note", func(t *testing.T) {
		plan := revisePlan(t, reviseRecords(t, "Lanes hand the work on at \"about 250k tokens of context\".", "accepted"), reviseNotes())
		if plan.Counts.Revisions != 0 || !reflect.DeepEqual(plan.Unmatched, []string{"old-fact"}) || plan.Diff != "" {
			t.Fatalf("plan = %+v", plan)
		}
	})
	for _, outcome := range []string{"rejected", ""} {
		plan := revisePlan(t, reviseRecords(t, staleClaim, outcome), reviseNotes())
		if plan.Counts != (RevisionCounts{}) || plan.Diff != "" {
			t.Fatalf("outcome %q: counts = %+v", outcome, plan.Counts)
		}
	}
	t.Run("no supersedes edge", func(t *testing.T) {
		rs := reviseRecords(t, staleClaim, "")
		rs[1].Supersedes = nil
		rs = rs[:4]
		binding := feedbackItem(t, feedbackEval(t, rs), "prop").Binding
		ev := feedbackRecord("eval", &Feedback{Stage: "evaluation", ProposalID: "prop", ProposalBinding: binding, Coverage: "full", Outcome: "pass", Baseline: "b", Candidate: "c"})
		ev.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run-1"}
		rs = append(rs, ev)
		binding = feedbackItem(t, feedbackEval(t, rs), "eval").Binding
		rs = append(rs, feedbackRecord("disp", &Feedback{Stage: "disposition", EvaluationID: "eval", EvaluationBinding: binding, Outcome: "accepted"}))
		plan := revisePlan(t, rs, reviseNotes())
		if plan.Counts.Revisions != 0 || !reflect.DeepEqual(plan.Skipped, []RevisionSkip{{ProposalID: "prop", Reason: RevisionNoSupersededRecord}}) {
			t.Fatalf("plan = %+v", plan)
		}
	})
}

func TestPlanRevisionsSkipsSupersededSuccessorAndFlagsPersonDecision(t *testing.T) {
	rs := reviseRecords(t, staleClaim, "accepted")
	later := feedbackRecord("later-fact", nil)
	later.Supersedes = []string{"new-fact"}
	plan := revisePlan(t, append(rs, later), reviseNotes())
	if plan.Counts.Revisions != 0 || !reflect.DeepEqual(plan.Skipped, []RevisionSkip{{ProposalID: "prop", SupersededID: "old-fact", Reason: RevisionSuccessorSuperseded}}) {
		t.Fatalf("plan = %+v", plan)
	}

	rs = reviseRecords(t, staleClaim, "")
	rs[0].Kind = KindPersonDecision
	rs[0].Provenance = Provenance{Kind: ProvenanceRecordedPersonStatement, SourceRef: "example-chat", VerbatimStatement: "hand off at about 300k tokens of context"}
	rs = rs[:4]
	binding := feedbackItem(t, feedbackEval(t, rs), "prop").Binding
	ev := feedbackRecord("eval", &Feedback{Stage: "evaluation", ProposalID: "prop", ProposalBinding: binding, Coverage: "full", Outcome: "pass", Baseline: "b", Candidate: "c"})
	ev.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run-1"}
	rs = append(rs, ev)
	binding = feedbackItem(t, feedbackEval(t, rs), "eval").Binding
	rs = append(rs, feedbackRecord("disp", &Feedback{Stage: "disposition", EvaluationID: "eval", EvaluationBinding: binding, Outcome: "accepted"}))
	plan = revisePlan(t, rs, reviseNotes())
	if plan.Counts.Revisions != 2 || !reflect.DeepEqual(plan.Revisions[0].ReviewReasons, []ReviewReason{ReviewAssertedSupersessionOfPersonChoice}) {
		t.Fatalf("plan = %+v", plan.Revisions)
	}
}

func TestPlanRevisionsNoTrailingNewline(t *testing.T) {
	notes := []MarkdownFile{{RelativePath: "short.md", Content: []byte("Hand off at about 300k tokens of context.")}}
	plan := revisePlan(t, reviseRecords(t, staleClaim, "accepted"), notes)
	if plan.Counts.Revisions != 1 || !strings.Contains(plan.Diff, "@@ -1,1 +1,4 @@\n-Hand off at about 300k tokens of context.\n\\ No newline at end of file\n+Hand off at about 300k tokens of context.\n+\n") {
		t.Fatalf("diff = %q", plan.Diff)
	}
	if got := string(plan.Notes[0].After); !strings.HasSuffix(got, "-->\n") || !strings.HasPrefix(got, "Hand off at about 300k tokens of context.\n\n> Superseded") {
		t.Fatalf("after = %q", got)
	}
}

func TestRevisionTerms(t *testing.T) {
	for claim, want := range map[string][]string{
		"Say \"ok\" and `about   300K` and “Hand—off now”": {"about 300k", "hand-off now"},
		"An unquoted claim about handoffs.":                {"an unquoted claim about handoffs."},
		"Only \"ok\" is quoted.":                           nil,
	} {
		if got := revisionTerms(claim); !reflect.DeepEqual(got, want) {
			t.Errorf("revisionTerms(%q) = %v, want %v", claim, got, want)
		}
	}
}

// acceptChain appends an evaluation and an accepted disposition for "prop"
// to rs, which must end with the proposal.
func acceptChain(t *testing.T, rs []Record) []Record {
	t.Helper()
	binding := feedbackItem(t, feedbackEval(t, rs), "prop").Binding
	ev := feedbackRecord("eval", &Feedback{Stage: "evaluation", ProposalID: "prop", ProposalBinding: binding, Coverage: "full", Outcome: "pass", Baseline: "b", Candidate: "c"})
	ev.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run-1"}
	rs = append(rs, ev)
	r := feedbackEval(t, rs)
	if item := feedbackItem(t, r, "prop"); item.Status != "proposed" {
		return rs // inconclusive: no disposition can be accepted
	}
	binding = feedbackItem(t, r, "eval").Binding
	return append(rs, feedbackRecord("disp", &Feedback{Stage: "disposition", EvaluationID: "eval", EvaluationBinding: binding, Outcome: "accepted"}))
}

func TestPlanRevisionsConflictsAndMultipleSuccessors(t *testing.T) {
	t.Run("old record declares a conflict", func(t *testing.T) {
		rs := reviseRecords(t, staleClaim, "")[:4]
		other := feedbackRecord("other-fact", nil)
		rs[0].ConflictsWith = []string{"other-fact"}
		rs = acceptChain(t, append([]Record{other}, rs...))
		plan := revisePlan(t, rs, reviseNotes())
		if plan.Counts.AcceptedProposals != 1 || plan.Counts.Revisions != 0 || !reflect.DeepEqual(plan.Skipped, []RevisionSkip{{ProposalID: "prop", SupersededID: "old-fact", Reason: RevisionDeclaredConflict}}) {
			t.Fatalf("plan = %+v", plan)
		}
	})
	// Two successors must declare a conflict with each other, which makes a
	// proposal selecting either inconclusive, so it is never accepted and no
	// revision follows; multiple_successors guards the planner regardless.
	t.Run("two successors", func(t *testing.T) {
		rs := reviseRecords(t, staleClaim, "")[:4]
		alt := feedbackRecord("alt-fact", nil)
		alt.Supersedes = []string{"old-fact"}
		alt.ConflictsWith = []string{"new-fact"}
		rs[1].ConflictsWith = []string{"alt-fact"}
		rs = acceptChain(t, append([]Record{alt}, rs...))
		plan := revisePlan(t, rs, reviseNotes())
		if plan.Counts != (RevisionCounts{}) || plan.Diff != "" {
			t.Fatalf("plan = %+v", plan)
		}
		r := feedbackEval(t, rs)
		r.Feedback = append([]FeedbackItem(nil), r.Feedback...)
		for i := range r.Feedback {
			if r.Feedback[i].ID == "prop" {
				r.Feedback[i].Status = "accepted" // the guard, with the status forced
			}
		}
		for i := range r.Records {
			if r.Records[i].ID != "old-fact" {
				r.Records[i].ConflictPeers = nil
				r.Records[i].Status = StatusActive
			}
		}
		_, skips := revisionTargets(r)
		if !reflect.DeepEqual(skips, []RevisionSkip{{ProposalID: "prop", SupersededID: "old-fact", Reason: RevisionMultipleSuccessors}}) {
			t.Fatalf("skips = %+v", skips)
		}
	})
}

func TestPlanRevisionsSecondProposalForSameRecordIsSkipped(t *testing.T) {
	rs := reviseRecords(t, staleClaim, "accepted")
	again := feedbackRecord("prop", &Feedback{Stage: "proposal", ObservationID: "obs", SourceIDs: []string{"new-fact"}, Change: "Same change again.", Acceptance: "Same."})
	again.ID = "prop-2"
	r := feedbackEval(t, append(rs, again))
	for i := range r.Feedback {
		if r.Feedback[i].ID == "prop-2" {
			r.Feedback[i].Status = "accepted"
		}
	}
	_, skips := revisionTargets(r)
	if !reflect.DeepEqual(skips, []RevisionSkip{{ProposalID: "prop-2", SupersededID: "old-fact", Reason: RevisionAlreadyPlanned}}) {
		t.Fatalf("skips = %+v", skips)
	}
}

func TestNoteRefsStayInsideMemoryRootAndSkipHidden(t *testing.T) {
	ref := "../outside.md; /private/example/other/x.md, " + reviseRoot + "/../outside.md " + reviseRoot + "/.private/x.md sub/.cache/x.md .hidden.md " + reviseRoot + "/ok.md#a sub/ok.md"
	if got := noteRefs(ref, reviseRoot); !reflect.DeepEqual(got, []string{"ok.md", "sub/ok.md"}) {
		t.Fatalf("noteRefs = %v", got)
	}
}
