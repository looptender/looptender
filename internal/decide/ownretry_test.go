package decide

import (
	"testing"
	"time"
)

func TestOnlyBBsOwnRetryOfAnAcceptedTurnIsItsOwn(t *testing.T) {
	at := time.UnixMilli(1795000000000)
	own := func() RetryEvidence {
		return RetryEvidence{
			Rows:          []QueuedRow{{ID: "qm_example1", Retry: true, State: "scheduled", WaitingOn: "time", Reason: "Rate limited", SendAt: at}},
			FailedRequest: "creq_example1", AcceptanceKnown: true, InputAccepted: true,
			DecidedRequest: "creq_example1", DecidedReason: "Rate limited", DecidedAt: at,
		}
	}
	for name, c := range map[string]struct {
		change func(*RetryEvidence)
		want   RetryOwner
	}{
		"BB's own retry":                     {func(*RetryEvidence) {}, RetryOwn},
		"beside a person's message":          {func(e *RetryEvidence) { e.Rows = append(e.Rows, QueuedRow{ID: "qm_example2"}) }, RetryOwn},
		"nothing queued":                     {func(e *RetryEvidence) { e.Rows = nil }, RetryAbsent},
		"only a person's message":            {func(e *RetryEvidence) { e.Rows[0].Retry = false }, RetryAbsent},
		"the provider never accepted it":     {func(e *RetryEvidence) { e.InputAccepted = false }, RetryUndelivered},
		"superseded by a newer turn":         {func(e *RetryEvidence) { e.Rows[0].WaitingOn, e.Rows[0].SendAt = "superseded", time.Time{} }, RetryUndelivered},
		"a superseded one beside BB's":       {func(e *RetryEvidence) { e.Rows = append(e.Rows, QueuedRow{Retry: true, WaitingOn: "superseded"}) }, RetryUndelivered},
		"acceptance not reported":            {func(e *RetryEvidence) { e.AcceptanceKnown, e.InputAccepted = false, false }, RetryUnproven},
		"scheduled by a person":              {func(e *RetryEvidence) { e.Rows[0].Reason = "fictional reason" }, RetryUnproven},
		"moved by a person":                  {func(e *RetryEvidence) { e.Rows[0].SendAt = at.Add(time.Hour) }, RetryUnproven},
		"no time":                            {func(e *RetryEvidence) { e.Rows[0].SendAt = time.Time{} }, RetryUnproven},
		"no time on either side":             {func(e *RetryEvidence) { e.Rows[0].SendAt, e.DecidedAt = time.Time{}, time.Time{} }, RetryUnproven},
		"no reason":                          {func(e *RetryEvidence) { e.Rows[0].Reason, e.DecidedReason = "", "" }, RetryUnproven},
		"no recorded decision":               {func(e *RetryEvidence) { e.DecidedRequest, e.DecidedReason, e.DecidedAt = "", "", time.Time{} }, RetryUnproven},
		"the decision is about another turn": {func(e *RetryEvidence) { e.DecidedRequest = "creq_example2" }, RetryUnproven},
		"no request reported on either side": {func(e *RetryEvidence) { e.FailedRequest, e.DecidedRequest = "", "" }, RetryUnproven},
		"already being sent":                 {func(e *RetryEvidence) { e.Rows[0].State = "claimed" }, RetryUnproven},
		"no row id":                          {func(e *RetryEvidence) { e.Rows[0].ID = "" }, RetryUnproven},
		"two retries":                        {func(e *RetryEvidence) { e.Rows = append(e.Rows, e.Rows[0]) }, RetryUnproven},
	} {
		e := own()
		c.change(&e)
		got, row := OwnRetry(e)
		if got != c.want || (row.ID != "") != (c.want == RetryOwn) {
			t.Errorf("%s: %s %+v, want %s", name, got, row, c.want)
		}
	}
}
