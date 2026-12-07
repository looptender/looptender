package cortexrecords

const (
	QueueNeedsProposal    = "proposal"
	QueueNeedsEvaluation  = "evaluation"
	QueueNeedsDisposition = "disposition"
	QueueNeedsReconcile   = "reconcile"
)

type QueueItem struct {
	ID            string `json:"id"`
	Stage         string `json:"stage"`
	ObservationID string `json:"observationId,omitempty"`
	Status        string `json:"status"`
	Next          string `json:"next"`
}

type QueueCounts struct {
	Open             int `json:"open"`
	NeedsProposal    int `json:"needsProposal"`
	NeedsEvaluation  int `json:"needsEvaluation"`
	NeedsDisposition int `json:"needsDisposition"`
	NeedsReconcile   int `json:"needsReconcile"`
}

func FeedbackQueue(r Result) ([]QueueItem, QueueCounts) {
	byID := map[string]EvaluatedRecord{}
	for _, rec := range r.Records {
		byID[rec.ID] = rec
	}
	closed := func(rec EvaluatedRecord) bool {
		return rec.Status == StatusResolved || rec.Status == StatusSuperseded || len(rec.AssertedSupersededBy) > 0
	}
	evaluated := map[string]bool{}
	for _, rec := range r.Records {
		if f := rec.Feedback; f != nil && f.Stage == "evaluation" {
			evaluated[f.ProposalID] = true
		}
	}
	accepted := map[string]bool{}
	openProposal := map[string]bool{}
	var proposals []QueueItem
	for _, item := range r.Feedback {
		if item.Stage != "proposal" {
			continue
		}
		rec := byID[item.ID]
		obs := rec.Feedback.ObservationID
		if item.Status == "accepted" {
			accepted[obs] = true
		}
		if item.Status == "accepted" || item.Status == "rejected" || closed(rec) {
			continue
		}
		next := QueueNeedsDisposition
		switch {
		case item.Status == "inconclusive":
			next = QueueNeedsReconcile
		case !evaluated[item.ID]:
			next = QueueNeedsEvaluation
		}
		openProposal[obs] = true
		proposals = append(proposals, QueueItem{ID: item.ID, Stage: item.Stage, ObservationID: obs, Status: item.Status, Next: next})
	}
	var out []QueueItem
	var counts QueueCounts
	add := func(q QueueItem) {
		out = append(out, q)
		counts.Open++
		switch q.Next {
		case QueueNeedsProposal:
			counts.NeedsProposal++
		case QueueNeedsEvaluation:
			counts.NeedsEvaluation++
		case QueueNeedsDisposition:
			counts.NeedsDisposition++
		case QueueNeedsReconcile:
			counts.NeedsReconcile++
		}
	}
	for _, item := range r.Feedback {
		if item.Stage != "observation" || accepted[item.ID] || openProposal[item.ID] || closed(byID[item.ID]) {
			continue
		}
		next := QueueNeedsProposal
		if item.Status == "inconclusive" {
			next = QueueNeedsReconcile
		}
		add(QueueItem{ID: item.ID, Stage: item.Stage, Status: item.Status, Next: next})
	}
	for _, q := range proposals {
		add(q)
	}
	return out, counts
}
