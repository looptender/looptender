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
	RetrySuperseded  RetryOwner = "superseded"
	RetryGone        RetryOwner = "gone"
	RetryUnproven    RetryOwner = "unproven"
)

func (o RetryOwner) NeverDelivered() bool { return o == RetryUndelivered || o == RetrySuperseded }

func OwnRetry(e RetryEvidence) (RetryOwner, QueuedRow) {
	var retries []QueuedRow
	var latest time.Time
	superseded := false
	for _, r := range e.Rows {
		if r.Retry {
			retries = append(retries, r)
			if r.SendAt.After(latest) {
				latest = r.SendAt
			}
			superseded = superseded || r.WaitingOn == "superseded"
		}
	}
	switch {
	case len(retries) == 0:
		return RetryAbsent, QueuedRow{}
	case superseded && len(retries) == 1:
		return RetrySuperseded, QueuedRow{}
	case superseded || e.AcceptanceKnown && !e.InputAccepted:
		return RetryUndelivered, QueuedRow{}
	case len(retries) > 1 || !e.AcceptanceKnown:
		return RetryUnproven, QueuedRow{SendAt: latest}
	}
	r := retries[0]
	if r.ID == "" || r.State != "scheduled" || r.SendAt.IsZero() || !r.SendAt.Equal(e.DecidedAt) ||
		r.Reason == "" || r.Reason != e.DecidedReason || e.FailedRequest == "" || e.FailedRequest != e.DecidedRequest {
		return RetryUnproven, QueuedRow{SendAt: latest}
	}
	return RetryOwn, r
}
