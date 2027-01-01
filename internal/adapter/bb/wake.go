package bb

import (
	"context"
	"encoding/json"
	"time"
)

func (a *Adapter) PollWake(ctx context.Context) bool {
	before := a.loadCursor().LastSeq
	c, ok := a.scan(ctx)
	a.turnEndedAt = time.Time{}
	if !ok || ctx.Err() != nil {
		return false
	}
	a.turnEndedAt = c.TurnEndedAt
	return c.ChildOutcomeSeq > before && c.ChildOutcomeSeq >= c.TurnSeq
}

func childOutcome(e event, parent string) bool {
	ok, _ := childNotice(e, parent)
	return ok
}

func childNotice(e event, parent string) (notice, completed bool) {
	if e.Type != "client/turn/requested" {
		return false, false
	}
	var d struct {
		Initiator string `json:"initiator"`
		Kind      string `json:"systemMessageKind"`
		RetryOf   string `json:"retryOfRequestId"`
		Subject   struct {
			Kind     string `json:"kind"`
			Thread   string `json:"threadId"`
			Count    int    `json:"count"`
			Outcomes []struct {
				Thread string `json:"threadId"`
				Status string `json:"status"`
			} `json:"outcomes"`
		} `json:"systemMessageSubject"`
	}
	if json.Unmarshal(e.Data, &d) != nil || d.Initiator != "system" || d.RetryOf != "" {
		return false, false
	}
	s := d.Subject
	if len(s.Outcomes) == 0 || len(s.Outcomes) > 200 {
		return false, false
	}
	seen := map[string]bool{}
	completed = true
	for _, o := range s.Outcomes {
		if !childIDPattern.MatchString(o.Thread) || o.Thread == parent || seen[o.Thread] {
			return false, false
		}
		seen[o.Thread] = true
		if o.Status != "completed" && o.Status != "failed" && o.Status != "interrupted" {
			return false, false
		}
		completed = completed && o.Status == "completed"
	}
	if d.Kind == "child-outcome-batch" {
		notice = s.Kind == "thread-batch" && s.Count == len(s.Outcomes)
	} else {
		notice = s.Kind == "thread" && len(s.Outcomes) == 1 && s.Thread == s.Outcomes[0].Thread && d.Kind == "child-"+s.Outcomes[0].Status
	}
	return notice, notice && completed
}
