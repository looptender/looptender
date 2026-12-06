package cortexrecords

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Frozen digests of the fictional fixture; see docs/cortex-records.md.
const (
	fixtureProposalBinding   = "sha256:7701b5f19d02683847271ba9ed9c127af5ccea72b7c0facc44733c8635d5cafe"
	fixtureEvaluationBinding = "sha256:ea64cc056ea4a225bf37cf14aa4a0e111c4c3bc1266af06b55030ca79732be8d"
)

func fixtureProposal() *Feedback {
	return &Feedback{Stage: "proposal", ObservationID: "observation", SourceIDs: []string{"source-v1"}, Change: "Retain all exact-scope exception records.", Acceptance: "Baseline loses the exception; candidate retains exception and hold."}
}

// unbound is the record as a caller supplies it: the binding key left out.
func unbound(t *testing.T, r Record) []byte {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	fb := obj["feedback"].(map[string]any)
	delete(fb, "proposalBinding")
	delete(fb, "evaluationBinding")
	out, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func fixtureEvaluation(binding string) Record {
	r := feedbackRecord("evaluation-1", &Feedback{Stage: "evaluation", ProposalID: "proposal-v1", ProposalBinding: binding, Coverage: "full", Outcome: "pass", Baseline: "Exception omitted; hold retained.", Candidate: "Exception and hold retained."})
	r.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run-1"}
	return r
}

func fixtureDisposition(binding string) Record {
	return feedbackRecord("review-1", &Feedback{Stage: "disposition", EvaluationID: "evaluation-1", EvaluationBinding: binding, Outcome: "accepted"})
}

func appendOK(t *testing.T, files []MarkdownFile, record []byte) ([]MarkdownFile, FeedbackItem) {
	t.Helper()
	got, err := AppendFeedback(files, 0, record)
	if err != nil {
		t.Fatalf("append refused: %v", err)
	}
	next := append([]MarkdownFile{}, files...)
	next[0].Content = got.Content
	return next, got.Item
}

func requireAppendCode(t *testing.T, files []MarkdownFile, record []byte, want RefusalCode) {
	t.Helper()
	got, err := AppendFeedback(files, 0, record)
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Code != want {
		t.Fatalf("want %s, got %v", want, err)
	}
	if got.Content != nil {
		t.Fatal("content returned with a refusal")
	}
}

// The sequential lifecycle from the fixture, written by AppendFeedback alone:
// the filled bindings must equal the frozen fixture digests.
func TestAppendFeedbackSequentialLifecycle(t *testing.T) {
	files := []MarkdownFile{{"feedback.md", []byte("# Fictional feedback\n")}}
	steps := []struct {
		record      []byte
		stage, stat string
		binding     string
	}{
		{mustJSON(t, feedbackRecord("source-v1", nil)), "", "", ""},
		{mustJSON(t, feedbackRecord("observation", &Feedback{Stage: "observation"})), "observation", "untested", ""},
		{mustJSON(t, feedbackRecord("proposal-v1", fixtureProposal())), "proposal", "proposed", fixtureProposalBinding},
		{unbound(t, fixtureEvaluation("")), "evaluation", "proposed", fixtureEvaluationBinding},
		{unbound(t, fixtureDisposition("")), "disposition", "accepted", ""},
	}
	// A plain record cannot be appended: the writer is for feedback only.
	requireAppendCode(t, files, steps[0].record, RefusalFeedback)
	files[0].Content = append(files[0].Content, []byte("\n"+fence(string(steps[0].record)))...)
	for _, s := range steps[1:] {
		var item FeedbackItem
		files, item = appendOK(t, files, s.record)
		if item.Stage != s.stage || item.Status != s.stat || item.Binding != s.binding {
			t.Fatalf("%s: got %+v", s.stage, item)
		}
	}
	r, err := Evaluate(files)
	if err != nil {
		t.Fatal(err)
	}
	var disp Record
	for _, rec := range r.Records {
		if rec.ID == "review-1" {
			disp = rec.Record
		}
	}
	if disp.Feedback == nil || disp.Feedback.EvaluationBinding != fixtureEvaluationBinding {
		t.Fatalf("disposition binding not filled: %+v", disp.Feedback)
	}
	if !bytes.HasPrefix(files[0].Content, []byte("# Fictional feedback\n\n```cortex-record\n")) {
		t.Fatalf("prose not kept: %q", files[0].Content[:60])
	}
}

func mustJSON(t *testing.T, r Record) []byte {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func lifecycleFiles(t *testing.T, upTo int) []MarkdownFile {
	t.Helper()
	rs := []Record{feedbackRecord("source-v1", nil), feedbackRecord("observation", &Feedback{Stage: "observation"}), feedbackRecord("proposal-v1", fixtureProposal()), fixtureEvaluation(fixtureProposalBinding), fixtureDisposition(fixtureEvaluationBinding)}
	return []MarkdownFile{{"feedback.md", []byte(feedbackText(rs[:upTo]))}}
}

func TestAppendFeedbackRefusesOutOfOrderAndDangling(t *testing.T) {
	obs := lifecycleFiles(t, 2)
	prop := lifecycleFiles(t, 3)
	eval := lifecycleFiles(t, 4)
	evalOf := func(proposal string) []byte {
		r := fixtureEvaluation("")
		r.ID = "evaluation-2"
		r.Feedback.ProposalID = proposal
		return unbound(t, r)
	}
	dispOf := func(evaluation string) []byte {
		r := fixtureDisposition("")
		r.ID = "review-2"
		r.Feedback.EvaluationID = evaluation
		r.Feedback.Outcome = "rejected"
		return unbound(t, r)
	}
	propOf := func(observation string, sources ...string) []byte {
		f := fixtureProposal()
		f.ObservationID = observation
		f.SourceIDs = sources
		return mustJSON(t, feedbackRecord("proposal-v2", f))
	}
	cases := []struct {
		name   string
		files  []MarkdownFile
		record []byte
		want   RefusalCode
	}{
		{"evaluation before any proposal", obs, evalOf("proposal-v1"), RefusalDanglingReference},
		{"evaluation of an observation", obs, evalOf("observation"), RefusalStageOrder},
		{"evaluation of a plain record", prop, evalOf("source-v1"), RefusalStageOrder},
		{"disposition before any evaluation", prop, dispOf("evaluation-1"), RefusalDanglingReference},
		{"disposition of a proposal", prop, dispOf("proposal-v1"), RefusalStageOrder},
		{"proposal of a proposal", prop, propOf("proposal-v1", "source-v1"), RefusalStageOrder},
		{"proposal of a missing observation", obs, propOf("observation-x", "source-v1"), RefusalDanglingReference},
		{"proposal with a missing source", obs, propOf("observation", "source-x"), RefusalDanglingReference},
		{"proposal with a feedback source", prop, propOf("observation", "proposal-v1"), RefusalStageOrder},
		{"duplicate ID", eval, unbound(t, fixtureEvaluation("")), RefusalDuplicateID},
		{"accepted disposition, binding filled (permitted)", eval, unbound(t, fixtureDisposition("")), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.want == "" {
				appendOK(t, c.files, c.record)
				return
			}
			requireAppendCode(t, c.files, c.record, c.want)
		})
	}
}

// The binding control: a receipt pinned to another proposal's revision. A
// writer that only concatenates (the hand-written scripts this replaces)
// produces a file the reader refuses; AppendFeedback refuses before returning
// content, and the same receipt with the binding left out is filled and kept.
func TestAppendFeedbackBindingControl(t *testing.T) {
	files := lifecycleFiles(t, 3)
	f2 := fixtureProposal()
	f2.Change = "Retain exception records in every scope."
	two := feedbackRecord("proposal-v2", f2)
	files[0].Content = append(files[0].Content, []byte(fence(string(mustJSON(t, two))))...)
	r, err := Evaluate(files)
	if err != nil {
		t.Fatal(err)
	}
	other := feedbackItem(t, r, "proposal-v2").Binding
	if other == "" || other == fixtureProposalBinding {
		t.Fatalf("control needs two distinct bindings, got %q", other)
	}
	wrong := mustJSON(t, fixtureEvaluation(other))

	naive := append([]MarkdownFile{}, files...)
	naive[0].Content = append(append([]byte{}, files[0].Content...), []byte(fence(string(wrong)))...)
	if _, err := Evaluate(naive); err == nil || err.(*RefusalError).Code != RefusalFeedbackBinding {
		t.Fatalf("naive concatenation should leave a file the reader refuses, got %v", err)
	}
	requireAppendCode(t, files, wrong, RefusalFeedbackBinding)

	_, item := appendOK(t, files, unbound(t, fixtureEvaluation("")))
	if item.Binding != fixtureEvaluationBinding {
		t.Fatalf("filled evaluation binding %q", item.Binding)
	}
}

// A dependency edited after its receipt makes the existing set stale; append
// refuses the whole set rather than adding to it.
func TestAppendFeedbackRefusesStaleExistingSet(t *testing.T) {
	files := lifecycleFiles(t, 4)
	files[0].Content = bytes.Replace(files[0].Content, []byte("Retain all exact-scope exception records."), []byte("Retain some exception records."), 1)
	requireAppendCode(t, files, unbound(t, fixtureDisposition("")), RefusalFeedbackBinding)
}

func TestAppendFeedbackRefusesHiddenBlockAndBadInput(t *testing.T) {
	files := lifecycleFiles(t, 2)
	hidden := []MarkdownFile{{"feedback.md", append(append([]byte{}, files[0].Content...), []byte("~~~text\nunclosed example\n")...)}}
	requireAppendCode(t, hidden, mustJSON(t, feedbackRecord("proposal-v1", fixtureProposal())), RefusalAppendNotRecognized)
	requireAppendCode(t, files, []byte(`{"schemaVersion":2,"schemaVersion":2}`), RefusalDuplicateKey)
	requireAppendCode(t, files, []byte(`{} {}`), RefusalTrailingData)
	requireAppendCode(t, files, []byte(`[]`), RefusalMalformedJSON)
	if _, err := AppendFeedback(files, 1, []byte(`{}`)); err == nil {
		t.Fatal("target out of range accepted")
	}
}

// Context files are validated with the target but never returned or changed.
func TestAppendFeedbackUsesContextFiles(t *testing.T) {
	src := []MarkdownFile{{"feedback.md", []byte(feedbackText([]Record{feedbackRecord("observation", &Feedback{Stage: "observation"})}))}, {"memory.md", []byte(feedbackText([]Record{feedbackRecord("source-v1", nil)}))}}
	keep := string(src[1].Content)
	got, err := AppendFeedback(src, 0, mustJSON(t, feedbackRecord("proposal-v1", fixtureProposal())))
	if err != nil {
		t.Fatal(err)
	}
	if got.Item.Binding != fixtureProposalBinding || string(src[1].Content) != keep || !bytes.HasPrefix(got.Content, src[0].Content) || strings.Contains(string(got.Content), `"id": "source-v1"`) {
		t.Fatalf("context handling: %+v", got.Item)
	}
}

func TestFeedbackQueue(t *testing.T) {
	var rs []Record
	src := func(id string) string {
		rs = append(rs, feedbackRecord(id, nil))
		return id
	}
	obs := func(id string, status RecordStatus) string {
		r := feedbackRecord(id, &Feedback{Stage: "observation"})
		r.Status = status
		rs = append(rs, r)
		return id
	}
	prop := func(id, o, s string) {
		rs = append(rs, feedbackRecord(id, &Feedback{Stage: "proposal", ObservationID: o, SourceIDs: []string{s}, Change: "c", Acceptance: "a"}))
	}
	s := src("source-1")
	obs("obs-a", StatusActive)
	obs("obs-b", StatusActive)
	prop("prop-b", "obs-b", s)
	obs("obs-c", StatusActive)
	prop("prop-c", "obs-c", s)
	obs("obs-d", StatusActive)
	prop("prop-d", "obs-d", s)
	obs("obs-e", StatusActive)
	prop("prop-e", "obs-e", s)
	obs("obs-f", StatusActive)
	prop("prop-f", "obs-f", s)
	obs("obs-g", StatusResolved)
	obs("obs-h", StatusConflict)
	files := []MarkdownFile{{"feedback.md", []byte(feedbackText(rs))}}
	eval := func(id, p, coverage, outcome string) {
		r := feedbackRecord(id, &Feedback{Stage: "evaluation", ProposalID: p, Coverage: coverage, Outcome: outcome, Baseline: "b", Candidate: "c"})
		r.Verification = &Verification{Kind: EvidenceTestRun, Ref: "example-run"}
		files, _ = appendOK(t, files, unbound(t, r))
	}
	disp := func(id, e, outcome string) {
		files, _ = appendOK(t, files, unbound(t, feedbackRecord(id, &Feedback{Stage: "disposition", EvaluationID: e, Outcome: outcome})))
	}
	eval("eval-c", "prop-c", "full", "pass")
	eval("eval-d", "prop-d", "partial", "inconclusive")
	eval("eval-e", "prop-e", "full", "pass")
	disp("disp-e", "eval-e", "accepted")
	eval("eval-f", "prop-f", "full", "fail")
	disp("disp-f", "eval-f", "rejected")
	r, err := Evaluate(files)
	if err != nil {
		t.Fatal(err)
	}
	items, counts := FeedbackQueue(r)
	want := []QueueItem{
		{ID: "obs-a", Stage: "observation", Status: "untested", Next: QueueNeedsProposal},
		{ID: "obs-f", Stage: "observation", Status: "proposed", Next: QueueNeedsProposal},
		{ID: "obs-h", Stage: "observation", Status: "inconclusive", Next: QueueNeedsReconcile},
		{ID: "prop-b", Stage: "proposal", ObservationID: "obs-b", Status: "proposed", Next: QueueNeedsEvaluation},
		{ID: "prop-c", Stage: "proposal", ObservationID: "obs-c", Status: "proposed", Next: QueueNeedsDisposition},
		{ID: "prop-d", Stage: "proposal", ObservationID: "obs-d", Status: "inconclusive", Next: QueueNeedsReconcile},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("queue:\n got %+v\nwant %+v", items, want)
	}
	if counts != (QueueCounts{Open: 6, NeedsProposal: 2, NeedsEvaluation: 1, NeedsDisposition: 1, NeedsReconcile: 2}) {
		t.Fatalf("counts %+v", counts)
	}
}

// Text with < > & is written unescaped, and the record still validates.
func TestAppendFeedbackKeepsHTMLCharactersReadable(t *testing.T) {
	files := lifecycleFiles(t, 1)
	obs := feedbackRecord("observation", &Feedback{Stage: "observation"})
	obs.Claim = "Lane read <AGENTS.md> & skipped a step."
	got, err := AppendFeedback(files, 0, mustJSON(t, obs))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got.Content, []byte(`"claim": "Lane read <AGENTS.md> & skipped a step."`)) {
		t.Fatalf("escaped or missing claim:\n%s", got.Content)
	}
}
