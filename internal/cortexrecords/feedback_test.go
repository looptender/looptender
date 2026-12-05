package cortexrecords

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func feedbackRecord(id string, f *Feedback) Record {
	version := SchemaVersion
	if f != nil {
		version = FeedbackSchemaVersion
	}
	return Record{SchemaVersion: version, ID: id, Kind: KindFact, Scope: "example/project", Claim: "Retain the project exception.", Status: StatusActive, ObservedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Provenance: Provenance{Kind: ProvenanceAgentClaim, SourceRef: "example-observation"}, Feedback: f}
}
func feedbackText(rs []Record) string {
	var b strings.Builder
	for _, r := range rs {
		raw, err := json.Marshal(r)
		if err != nil {
			panic(err)
		}
		b.WriteString(fence(string(raw)))
	}
	return b.String()
}
func feedbackEval(t *testing.T, rs []Record) Result {
	t.Helper()
	got, err := evaluateText(feedbackText(rs))
	if err != nil {
		t.Fatal(err)
	}
	return got
}
func feedbackItem(t *testing.T, r Result, id string) FeedbackItem {
	t.Helper()
	for _, item := range r.Feedback {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("missing feedback %s", id)
	return FeedbackItem{}
}
func feedbackLifecycle(t *testing.T) []Record {
	t.Helper()
	rs := []Record{
		feedbackRecord("source-v1", nil),
		feedbackRecord("observation", &Feedback{Stage: "observation"}),
		feedbackRecord("proposal-v1", &Feedback{Stage: "proposal", ObservationID: "observation", SourceIDs: []string{"source-v1"}, Change: "Retain all exact-scope exception records.", Acceptance: "Baseline loses the exception; candidate retains exception and hold."}),
	}
	binding := feedbackItem(t, feedbackEval(t, rs), "proposal-v1").Binding
	ev := feedbackRecord("evaluation-1", &Feedback{Stage: "evaluation", ProposalID: "proposal-v1", ProposalBinding: binding, Coverage: "full", Outcome: "pass", Baseline: "Exception omitted; hold retained.", Candidate: "Exception and hold retained."})
	ev.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run-1"}
	rs = append(rs, ev)
	binding = feedbackItem(t, feedbackEval(t, rs), "evaluation-1").Binding
	rs = append(rs, feedbackRecord("review-1", &Feedback{Stage: "disposition", EvaluationID: "evaluation-1", EvaluationBinding: binding, Outcome: "accepted"}))
	return rs
}
func TestFeedbackLifecycle(t *testing.T) {
	rs := feedbackLifecycle(t)
	if got := feedbackItem(t, feedbackEval(t, rs[:2]), "observation").Status; got != "untested" {
		t.Fatal(got)
	}
	for _, n := range []int{3, 4} {
		if got := feedbackItem(t, feedbackEval(t, rs[:n]), "proposal-v1").Status; got != "proposed" {
			t.Fatalf("pass alone promoted: %s", got)
		}
	}
	result := feedbackEval(t, rs)
	if got := feedbackItem(t, result, "proposal-v1").Status; got != "accepted" {
		t.Fatal(got)
	}
	for _, r := range result.Records {
		if r.GrantsPermission || r.TrustState != TrustStateUnverified {
			t.Fatal("authority invented")
		}
	}
	if result.Summary.RuntimeAuthority != "none" {
		t.Fatal("runtime authority invented")
	}
	if !reflect.DeepEqual(result, feedbackEval(t, rs)) {
		t.Fatal("repeat inspection changed result")
	}
	rs[4].Feedback.Outcome = "rejected"
	if got := feedbackItem(t, feedbackEval(t, rs), "proposal-v1").Status; got != "rejected" {
		t.Fatal(got)
	}
	// Input order is presentation only; typed edges do not rely on chronological order.
	for a, b := 0, len(rs)-1; a < b; a, b = a+1, b-1 {
		rs[a], rs[b] = rs[b], rs[a]
	}
	if got := feedbackItem(t, feedbackEval(t, rs), "proposal-v1").Status; got != "rejected" {
		t.Fatal(got)
	}
}
func TestFeedbackStaleBindings(t *testing.T) {
	cases := map[string]func([]Record){
		"source claim":         func(r []Record) { r[0].Claim += " changed" },
		"source provenance":    func(r []Record) { r[0].Provenance.SourceRef += "-changed" },
		"source status":        func(r []Record) { r[0].Status = StatusUnknown },
		"observation":          func(r []Record) { r[1].Claim += " changed" },
		"proposal change":      func(r []Record) { r[2].Feedback.Change += " changed" },
		"proposal acceptance":  func(r []Record) { r[2].Feedback.Acceptance += " changed" },
		"proposal timestamp":   func(r []Record) { r[2].ObservedAt = r[2].ObservedAt.Add(time.Second) },
		"proposal envelope":    func(r []Record) { r[2].Claim += " changed" },
		"evaluation baseline":  func(r []Record) { r[3].Feedback.Baseline += " changed" },
		"evaluation candidate": func(r []Record) { r[3].Feedback.Candidate += " changed" },
		"evaluation reference": func(r []Record) { r[3].Verification.Ref += "-changed" },
		"proposal binding":     func(r []Record) { r[3].Feedback.ProposalBinding = "sha256:" + strings.Repeat("0", 64) },
		"evaluation binding":   func(r []Record) { r[4].Feedback.EvaluationBinding = "sha256:" + strings.Repeat("0", 64) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			rs := feedbackLifecycle(t)
			change(rs)
			requireCode(t, feedbackText(rs), RefusalFeedbackBinding)
		})
	}
}
func TestFeedbackInvalidEdgesAndOutcomes(t *testing.T) {
	cases := []struct {
		name   string
		change func([]Record)
		code   RefusalCode
	}{
		{"partial pass", func(r []Record) { r[3].Feedback.Coverage = "partial" }, RefusalFeedback},
		{"missing outcome", func(r []Record) { r[3].Feedback.Outcome = "" }, RefusalFeedback},
		{"missing baseline", func(r []Record) { r[3].Feedback.Baseline = "" }, RefusalFeedback},
		{"missing candidate", func(r []Record) { r[3].Feedback.Candidate = "" }, RefusalFeedback},
		{"missing reference", func(r []Record) { r[3].Verification.Ref = "" }, RefusalFeedback},
		{"completion is not test", func(r []Record) { r[3].Verification.Kind = EvidenceLaneCompleted }, RefusalFeedback},
		{"no verification", func(r []Record) { r[3].Verification = nil }, RefusalFeedback},
		{"no source", func(r []Record) { r[2].Feedback.SourceIDs = nil }, RefusalFeedback},
		{"duplicate source", func(r []Record) { r[2].Feedback.SourceIDs = []string{"source-v1", "source-v1"} }, RefusalDuplicateReference},
		{"feedback source", func(r []Record) { r[2].Feedback.SourceIDs = []string{"observation"} }, RefusalFeedback},
		{"self source", func(r []Record) { r[2].Feedback.SourceIDs = []string{"proposal-v1"} }, RefusalSelfReference},
		{"missing source", func(r []Record) { r[2].Feedback.SourceIDs = []string{"missing"} }, RefusalDanglingReference},
		{"cross scope", func(r []Record) { r[0].Scope = "example/other" }, RefusalInvalidScope},
		{"wrong observation stage", func(r []Record) { r[2].Feedback.ObservationID = "source-v1" }, RefusalFeedback},
		{"wrong proposal stage", func(r []Record) { r[3].Feedback.ProposalID = "observation" }, RefusalFeedback},
		{"wrong evaluation stage", func(r []Record) { r[4].Feedback.EvaluationID = "proposal-v1" }, RefusalFeedback},
		{"disposition invalid outcome", func(r []Record) { r[4].Feedback.Outcome = "promoted" }, RefusalFeedback},
		{"stage unknown", func(r []Record) { r[4].Feedback.Stage = "promotion" }, RefusalFeedback},
		{"too long acceptance", func(r []Record) { r[2].Feedback.Acceptance = strings.Repeat("a", MaxClaimBytes+1) }, RefusalFeedback},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := feedbackLifecycle(t)
			tc.change(r)
			// Isolate coverage validation before any disposition binding.
			if tc.name == "partial pass" {
				r = r[:4]
			}
			requireCode(t, feedbackText(r), tc.code)
		})
	}
	for _, outcome := range []string{"fail", "inconclusive"} {
		t.Run("accept "+outcome, func(t *testing.T) {
			r := feedbackLifecycle(t)
			r[3].Feedback.Outcome = outcome
			r[4].Feedback.EvaluationBinding = feedbackItem(t, feedbackEval(t, r[:4]), "evaluation-1").Binding
			requireCode(t, feedbackText(r), RefusalFeedback)
		})
	}
	r := feedbackLifecycle(t)
	r = append(r, r[3])
	requireCode(t, feedbackText(r), RefusalDuplicateID)
}
func TestFeedbackConflictingAndPartialEvidence(t *testing.T) {
	for _, variant := range []string{"pass-fail", "partial", "inconclusive", "decisions", "source conflict", "observation conflict", "evaluation conflict", "disposition conflict"} {
		t.Run(variant, func(t *testing.T) {
			r := feedbackLifecycle(t)
			switch variant {
			case "pass-fail", "partial", "inconclusive":
				ev := feedbackRecord("evaluation-2", &Feedback{Stage: "evaluation", ProposalID: "proposal-v1", ProposalBinding: r[3].Feedback.ProposalBinding, Coverage: "full", Outcome: "fail", Baseline: "Baseline result.", Candidate: "Candidate result."})
				if variant == "partial" {
					ev.Feedback.Coverage = "partial"
					ev.Feedback.Outcome = "inconclusive"
				}
				if variant == "inconclusive" {
					ev.Feedback.Outcome = "inconclusive"
				}
				ev.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run-2"}
				r = append(r, ev)
			case "decisions":
				r = append(r, feedbackRecord("review-2", &Feedback{Stage: "disposition", EvaluationID: "evaluation-1", EvaluationBinding: r[4].Feedback.EvaluationBinding, Outcome: "rejected"}))
			default:
				id := map[string]string{"source conflict": "source-v1", "observation conflict": "observation", "evaluation conflict": "evaluation-1", "disposition conflict": "review-1"}[variant]
				conflict := feedbackRecord("contrary", nil)
				conflict.ConflictsWith = []string{id}
				r = append(r, conflict)
			}
			got := feedbackEval(t, r)
			if feedbackItem(t, got, "proposal-v1").Status != "inconclusive" {
				t.Fatal("favorable receipt hid conflicting/incomplete evidence")
			}
			if len(got.Records) != len(r) {
				t.Fatal("evidence dropped")
			}
			// Timestamps never choose a winning receipt.
			r[len(r)-1].ObservedAt = r[len(r)-1].ObservedAt.Add(-24 * time.Hour)
			if feedbackItem(t, feedbackEval(t, r), "proposal-v1").Status != "inconclusive" {
				t.Fatal("timestamp selected winner")
			}
		})
	}
}
func TestFeedbackStrictSchema(t *testing.T) {
	r := feedbackLifecycle(t)
	text := feedbackText(r)
	cases := []struct {
		name, raw string
		code      RefusalCode
	}{
		{"v1 feedback", strings.Replace(text, `"schemaVersion":2`, `"schemaVersion":1`, 1), RefusalUnknownField},
		{"v2 missing feedback", strings.Replace(fence(basic()), `"schemaVersion":1`, `"schemaVersion":2`, 1), RefusalUnsupportedSchema},
		{"duplicate", strings.Replace(text, `"stage":"observation"`, `"stage":"observation","stage":"observation"`, 1), RefusalDuplicateKey},
		{"case", strings.Replace(text, `"stage":"observation"`, `"Stage":"observation"`, 1), RefusalFeedback},
		{"unknown", strings.Replace(text, `"stage":"observation"`, `"stage":"observation","authority":true`, 1), RefusalUnknownField},
		{"wrong stage fields", strings.Replace(text, `"stage":"observation"`, `"stage":"observation","change":"x"`, 1), RefusalUnknownField},
		{"wrong type", strings.Replace(text, `"coverage":"full"`, `"coverage":true`, 1), RefusalFeedback},
		{"null", strings.Replace(text, `"sourceIds":["source-v1"]`, `"sourceIds":null`, 1), RefusalFeedback},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { requireCode(t, tc.raw, tc.code) })
	}
}
func TestFeedbackBindingVectorsAndLimits(t *testing.T) {
	rs := feedbackLifecycle(t)
	result := feedbackEval(t, rs)
	// Frozen independently reproducible normalized JSON vectors; changing the
	// encoding requires a new domain/version, not silently updating these hashes.
	want := map[string]string{
		"proposal-v1":  "sha256:7701b5f19d02683847271ba9ed9c127af5ccea72b7c0facc44733c8635d5cafe",
		"evaluation-1": "sha256:ea64cc056ea4a225bf37cf14aa4a0e111c4c3bc1266af06b55030ca79732be8d",
	}
	for id, expected := range want {
		if got := feedbackItem(t, result, id).Binding; got != expected {
			t.Errorf("%s binding = %s", id, got)
		}
	}
	raw := feedbackText(rs)
	changed := "Unbound prose\n" + strings.ReplaceAll(raw, `"2026-01-01T00:00:00Z"`, `"2025-12-31T19:00:00-05:00"`)
	got, err := evaluateText(changed)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Feedback, result.Feedback) {
		t.Fatal("format/UTC normalization changed binding")
	}
	rs[0].Supersedes = []string{} // omitted empty arrays normalize to absence.
	if !reflect.DeepEqual(feedbackEval(t, rs).Feedback, result.Feedback) {
		t.Fatal("empty optional array changed binding")
	}
}
func TestFeedbackFictionalWalkthrough(t *testing.T) {
	raw, err := os.ReadFile("testdata/feedback.md")
	if err != nil {
		t.Fatal(err)
	}
	got, err := evaluateText(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if feedbackItem(t, got, "proposal-v1").Status != "accepted" || len(got.Records) != 5 {
		t.Fatal("walkthrough fixture drift")
	}
}

func TestFeedbackOrderedSourcesAndRecordFields(t *testing.T) {
	r := feedbackLifecycle(t)[:3]
	second := feedbackRecord("source-v2", nil)
	second.Claim = "A separate hold must remain visible."
	r = append(r, second)
	r[2].Feedback.SourceIDs = []string{"source-v1", "source-v2"}
	initial := feedbackItem(t, feedbackEval(t, r), "proposal-v1").Binding
	r[2].Feedback.SourceIDs = []string{"source-v2", "source-v1"}
	if feedbackItem(t, feedbackEval(t, r), "proposal-v1").Binding == initial {
		t.Fatal("source order unbound")
	}
	r[2].Feedback.SourceIDs = []string{"source-v1", "source-v2"}
	r[0].Supersedes = []string{"source-v2"}
	if feedbackItem(t, feedbackEval(t, r), "proposal-v1").Binding == initial {
		t.Fatal("source relationship unbound")
	}
	r[0].Supersedes = nil
	r[0].Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-source-test"}
	if feedbackItem(t, feedbackEval(t, r), "proposal-v1").Binding == initial {
		t.Fatal("source verification unbound")
	}
}

func TestFeedbackRejectedAndInconclusiveReceipts(t *testing.T) {
	for _, coverage := range []string{"full", "partial"} {
		t.Run(coverage, func(t *testing.T) {
			r := feedbackLifecycle(t)
			r[3].Feedback.Coverage = coverage
			r[3].Feedback.Outcome = "fail"
			expected := "rejected"
			if coverage == "partial" {
				r[3].Feedback.Outcome = "inconclusive"
				expected = "inconclusive"
			}
			r[4].Feedback.EvaluationBinding = feedbackItem(t, feedbackEval(t, r[:4]), "evaluation-1").Binding
			r[4].Feedback.Outcome = "rejected"
			if got := feedbackItem(t, feedbackEval(t, r), "proposal-v1").Status; got != expected {
				t.Fatalf("got %s want %s", got, expected)
			}
		})
	}
}
