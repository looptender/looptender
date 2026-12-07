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
		return nil, fieldFailure(RefusalFeedback, "", "stage")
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
		return nil, fieldFailure(RefusalFeedback, "", "stage")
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
				return nil, fieldFailure(RefusalFeedback, "", k)
			}
			for _, id := range ids {
				s, ok := id.(string)
				if !ok || !identifier(s, MaxIDBytes) {
					return nil, fieldFailure(RefusalFeedback, "", k)
				}
			}
			continue
		}
		s, ok := obj[k].(string)
		if !ok || !validText(s, MaxClaimBytes, true) {
			return nil, fieldFailure(RefusalFeedback, "", k)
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
		if f.Coverage != "full" && f.Coverage != "partial" {
			return nil, fieldFailure(RefusalFeedback, "", "coverage")
		}
		if (f.Outcome != "pass" && f.Outcome != "fail" && f.Outcome != "inconclusive") || (f.Coverage == "partial" && f.Outcome != "inconclusive") {
			return nil, fieldFailure(RefusalFeedback, "", "outcome")
		}
	}
	if stage == "disposition" && f.Outcome != "accepted" && f.Outcome != "rejected" {
		return nil, fieldFailure(RefusalFeedback, "", "outcome")
	}
	return &f, nil
}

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
	edge := func(from EvaluatedRecord, field, id, stage string) (EvaluatedRecord, error) {
		field = "feedback." + field
		if !identifier(id, MaxIDBytes) {
			return EvaluatedRecord{}, fieldFailure(RefusalFeedback, from.ID, field)
		}
		if id == from.ID {
			return EvaluatedRecord{}, fieldFailure(RefusalSelfReference, from.ID, field)
		}
		i, ok := byID[id]
		if !ok {
			return EvaluatedRecord{}, fieldFailure(RefusalDanglingReference, from.ID, field)
		}
		peer := records[i]
		if peer.Scope != from.Scope {
			return EvaluatedRecord{}, fieldFailure(RefusalInvalidScope, from.ID, field)
		}
		if (stage == "" && peer.Feedback != nil) || (stage != "" && (peer.Feedback == nil || peer.Feedback.Stage != stage)) {
			return EvaluatedRecord{}, fieldFailure(RefusalFeedback, from.ID, field)
		}
		return peer, nil
	}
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
			return nil, fieldFailure(RefusalFeedback, r.ID, "verification")
		}
		if f.Stage != "proposal" {
			continue
		}
		obs, err := edge(r, "observationId", f.ObservationID, "observation")
		if err != nil {
			return nil, err
		}
		dep := []EvaluatedRecord{r, obs}
		normalized := []Record{r.Record, obs.Record}
		seen := map[string]bool{}
		for _, id := range f.SourceIDs {
			if seen[id] {
				return nil, fieldFailure(RefusalDuplicateReference, r.ID, "feedback.sourceIds")
			}
			seen[id] = true
			src, err := edge(r, "sourceIds", id, "")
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
		p, err := edge(r, "proposalId", f.ProposalID, "proposal")
		if err != nil {
			return nil, err
		}
		if f.ProposalBinding != bindings[p.ID] {
			return nil, fieldFailure(RefusalFeedbackBinding, r.ID, "feedback.proposalBinding")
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
		ev, err := edge(r, "evaluationId", f.EvaluationID, "evaluation")
		if err != nil {
			return nil, err
		}
		if f.EvaluationBinding != bindings[ev.ID] {
			return nil, fieldFailure(RefusalFeedbackBinding, r.ID, "feedback.evaluationBinding")
		}
		if f.Outcome == "accepted" && (ev.Feedback.Coverage != "full" || ev.Feedback.Outcome != "pass") {
			return nil, fieldFailure(RefusalFeedback, r.ID, "feedback.outcome")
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
