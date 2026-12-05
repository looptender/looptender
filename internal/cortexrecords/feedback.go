package cortexrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

const (
	RefusalFeedback        RefusalCode = "invalid_feedback"
	RefusalFeedbackBinding RefusalCode = "stale_feedback_binding"
)

// Feedback is a supplied, stage-specific annotation, never control authority.
// decodeFeedback requires exactly the keys belonging to its stage.
type Feedback struct {
	Stage             string   `json:"stage"`
	ObservationID     string   `json:"observationId,omitempty"`
	SourceIDs         []string `json:"sourceIds,omitempty"`
	Change            string   `json:"change,omitempty"`
	Acceptance        string   `json:"acceptance,omitempty"`
	ProposalID        string   `json:"proposalId,omitempty"`
	ProposalBinding   string   `json:"proposalBinding,omitempty"`
	Coverage          string   `json:"coverage,omitempty"`
	Outcome           string   `json:"outcome,omitempty"`
	Baseline          string   `json:"baseline,omitempty"`
	Candidate         string   `json:"candidate,omitempty"`
	EvaluationID      string   `json:"evaluationId,omitempty"`
	EvaluationBinding string   `json:"evaluationBinding,omitempty"`
}

// FeedbackItem is PRIVATE derived presentation. Binding pins normalized records,
// not file bytes, artifact contents, authenticity, freshness or consumption.
type FeedbackItem struct {
	ID      string `json:"id"`
	Stage   string `json:"stage"`
	Binding string `json:"binding,omitempty"`
	Status  string `json:"status"`
}

func decodeFeedback(v any, path string, block int) (*Feedback, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, failure(RefusalFeedback)
	}
	stage, ok := obj["stage"].(string)
	if !ok {
		return nil, failure(RefusalFeedback)
	}
	keys := []string{"stage"}
	switch stage {
	case "observation":
	case "proposal":
		keys = append(keys, "observationId", "sourceIds", "change", "acceptance")
	case "evaluation":
		keys = append(keys, "proposalId", "proposalBinding", "coverage", "outcome", "baseline", "candidate")
	case "disposition":
		keys = append(keys, "evaluationId", "evaluationBinding", "outcome")
	default:
		return nil, failure(RefusalFeedback)
	}
	allowed := map[string]struct{}{}
	for _, k := range keys {
		allowed[k] = struct{}{}
	}
	if err := checkExactKeys(obj, allowed, "feedback", path, block); err != nil {
		return nil, err
	}
	for _, k := range keys {
		if k == "sourceIds" {
			ids, ok := obj[k].([]any)
			if !ok || len(ids) == 0 || len(ids) > MaxRefsPerRecord {
				return nil, failure(RefusalFeedback)
			}
			for _, id := range ids {
				s, ok := id.(string)
				if !ok || !identifier(s, MaxIDBytes) {
					return nil, failure(RefusalFeedback)
				}
			}
			continue
		}
		s, ok := obj[k].(string)
		if !ok || !validText(s, MaxClaimBytes, true) {
			return nil, failure(RefusalFeedback)
		}
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil, failure(RefusalFeedback)
	}
	var f Feedback
	if json.Unmarshal(raw, &f) != nil {
		return nil, failure(RefusalFeedback)
	}
	if stage == "evaluation" {
		if (f.Coverage != "full" && f.Coverage != "partial") || (f.Outcome != "pass" && f.Outcome != "fail" && f.Outcome != "inconclusive") || (f.Coverage == "partial" && f.Outcome != "inconclusive") {
			return nil, failure(RefusalFeedback)
		}
	}
	if stage == "disposition" && f.Outcome != "accepted" && f.Outcome != "rejected" {
		return nil, failure(RefusalFeedback)
	}
	return &f, nil
}

// feedbackDigest uses encoding/json on this ordered struct; see the frozen
// normalized encoding contract in docs/cortex-records.md. No ignored hash error.
func feedbackDigest(domain string, records []Record) (string, error) {
	b, err := json.Marshal(struct {
		Domain  string   `json:"domain"`
		Records []Record `json:"records"`
	}{domain, records})
	if err != nil {
		return "", failure(RefusalFeedback)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func evaluateFeedback(records []EvaluatedRecord, byID map[string]int) ([]FeedbackItem, error) {
	var items []FeedbackItem
	bindings := map[string]string{}
	// Typed edges form a fixed acyclic observation/source -> proposal ->
	// evaluation -> disposition graph, independent of file/record ordering.
	edge := func(from EvaluatedRecord, id, stage string) (EvaluatedRecord, error) {
		if !identifier(id, MaxIDBytes) {
			return EvaluatedRecord{}, recordFailure(RefusalFeedback, from.ID)
		}
		if id == from.ID {
			return EvaluatedRecord{}, recordFailure(RefusalSelfReference, from.ID)
		}
		i, ok := byID[id]
		if !ok {
			return EvaluatedRecord{}, recordFailure(RefusalDanglingReference, from.ID)
		}
		peer := records[i]
		if peer.Scope != from.Scope {
			return EvaluatedRecord{}, recordFailure(RefusalInvalidScope, from.ID)
		}
		if (stage == "" && peer.Feedback != nil) || (stage != "" && (peer.Feedback == nil || peer.Feedback.Stage != stage)) {
			return EvaluatedRecord{}, recordFailure(RefusalFeedback, from.ID)
		}
		return peer, nil
	}
	// Dependencies are retained for conservative conflict presentation, including
	// incoming declared conflict edges already computed by Evaluate.
	deps := map[string][]EvaluatedRecord{}
	evaluations := map[string][]EvaluatedRecord{}
	dispositions := map[string][]EvaluatedRecord{}
	hasProposal := map[string]bool{}
	for _, r := range records {
		f := r.Feedback
		if f == nil {
			continue
		}
		if f.Stage == "evaluation" && (r.Verification == nil || r.Verification.Kind != EvidenceTestRun || r.Verification.Ref == "") {
			return nil, recordFailure(RefusalFeedback, r.ID)
		}
		if f.Stage != "proposal" {
			continue
		}
		obs, err := edge(r, f.ObservationID, "observation")
		if err != nil {
			return nil, err
		}
		dep := []EvaluatedRecord{r, obs}
		normalized := []Record{r.Record, obs.Record}
		seen := map[string]bool{}
		for _, id := range f.SourceIDs {
			if seen[id] {
				return nil, recordFailure(RefusalDuplicateReference, r.ID)
			}
			seen[id] = true
			src, err := edge(r, id, "")
			if err != nil {
				return nil, err
			}
			dep = append(dep, src)
			normalized = append(normalized, src.Record)
		}
		binding, err := feedbackDigest("cortex-feedback-proposal-v1", normalized)
		if err != nil {
			return nil, err
		}
		bindings[r.ID] = binding
		deps[r.ID] = dep
		hasProposal[obs.ID] = true
	}
	for _, r := range records {
		f := r.Feedback
		if f == nil || f.Stage != "evaluation" {
			continue
		}
		p, err := edge(r, f.ProposalID, "proposal")
		if err != nil {
			return nil, err
		}
		if f.ProposalBinding != bindings[p.ID] {
			return nil, recordFailure(RefusalFeedbackBinding, r.ID)
		}
		binding, err := feedbackDigest("cortex-feedback-evaluation-v1", []Record{r.Record})
		if err != nil {
			return nil, err
		}
		bindings[r.ID] = binding
		evaluations[p.ID] = append(evaluations[p.ID], r)
	}
	for _, r := range records {
		f := r.Feedback
		if f == nil || f.Stage != "disposition" {
			continue
		}
		ev, err := edge(r, f.EvaluationID, "evaluation")
		if err != nil {
			return nil, err
		}
		if f.EvaluationBinding != bindings[ev.ID] {
			return nil, recordFailure(RefusalFeedbackBinding, r.ID)
		}
		if f.Outcome == "accepted" && (ev.Feedback.Coverage != "full" || ev.Feedback.Outcome != "pass") {
			return nil, recordFailure(RefusalFeedback, r.ID)
		}
		dispositions[ev.Feedback.ProposalID] = append(dispositions[ev.Feedback.ProposalID], r)
	}
	statuses := map[string]string{}
	for id, dep := range deps {
		status := "proposed"
		uncertain := false
		outcomes := map[string]bool{}
		choices := map[string]bool{}
		for _, r := range evaluations[id] {
			outcomes[r.Feedback.Outcome] = true
			if r.Feedback.Coverage == "partial" || r.Feedback.Outcome == "inconclusive" {
				uncertain = true
			}
		}
		for _, r := range dispositions[id] {
			choices[r.Feedback.Outcome] = true
		}
		all := append(append(append([]EvaluatedRecord{}, dep...), evaluations[id]...), dispositions[id]...)
		for _, r := range all {
			if r.Status == StatusConflict || len(r.ConflictPeers) > 0 {
				uncertain = true
			}
		}
		if choices["accepted"] {
			status = "accepted"
		}
		if choices["rejected"] {
			status = "rejected"
		}
		if uncertain || (outcomes["pass"] && outcomes["fail"]) || (choices["accepted"] && choices["rejected"]) {
			status = "inconclusive"
		}
		statuses[id] = status
	}
	for _, r := range records {
		f := r.Feedback
		if f == nil {
			continue
		}
		status := "untested"
		switch f.Stage {
		case "observation":
			if hasProposal[r.ID] {
				status = "proposed"
			}
			if r.Status == StatusConflict || len(r.ConflictPeers) > 0 {
				status = "inconclusive"
			}
		case "proposal":
			status = statuses[r.ID]
		case "evaluation":
			status = statuses[f.ProposalID]
		case "disposition":
			ev := records[byID[f.EvaluationID]]
			status = statuses[ev.Feedback.ProposalID]
		}
		items = append(items, FeedbackItem{ID: r.ID, Stage: f.Stage, Binding: bindings[r.ID], Status: status})
	}
	return items, nil
}
