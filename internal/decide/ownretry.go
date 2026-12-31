package decide

import "time"

type QueuedRow struct {
	ID        string
	Retry     bool
	State     string
	WaitingOn string
	Reason    string
	SendAt    time.Time
}

type RetryEvidence struct {
	Rows            []QueuedRow
	FailedRequest   string
	AcceptanceKnown bool
	InputAccepted   bool
	DecidedRequest  string
	DecidedReason   string
	DecidedAt       time.Time
}

type RetryOwner string

const (
	RetryAbsent      RetryOwner = "absent"
	RetryOwn         RetryOwner = "own"
	RetryUndelivered RetryOwner = "undelivered"
	RetryUnproven    RetryOwner = "unproven"
)

func OwnRetry(e RetryEvidence) (RetryOwner, QueuedRow) {
	var retries []QueuedRow
	undelivered := false
	for _, r := range e.Rows {
		if r.Retry {
			retries = append(retries, r)
			undelivered = undelivered || r.WaitingOn == "superseded"
		}
	}
	switch {
	case len(retries) == 0:
		return RetryAbsent, QueuedRow{}
	case undelivered || e.AcceptanceKnown && !e.InputAccepted:
		return RetryUndelivered, QueuedRow{}
	case len(retries) > 1 || !e.AcceptanceKnown:
		return RetryUnproven, QueuedRow{}
	}
	r := retries[0]
	if r.ID == "" || r.State != "scheduled" || r.SendAt.IsZero() || !r.SendAt.Equal(e.DecidedAt) ||
		r.Reason == "" || r.Reason != e.DecidedReason || e.FailedRequest == "" || e.FailedRequest != e.DecidedRequest {
		return RetryUnproven, QueuedRow{}
	}
	return RetryOwn, r
}
