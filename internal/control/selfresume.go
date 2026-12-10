package control

import (
	"errors"
	"fmt"
	"time"
)

const (
	HoldOriginTransfer     = "transfer"
	HoldOriginOwnerRequest = "owner_request"
)

const (
	TransferHoldKept     = "kept"
	TransferHoldRelease  = "release"
	TransferHoldTransfer = "transfer"
)

type HoldOrigin struct {
	Kind       string    `json:"kind"`
	Thread     string    `json:"thread"`
	Generation uint64    `json:"generation"`
	At         time.Time `json:"at"`
}

type SelfResume struct {
	Thread     string    `json:"thread"`
	Generation uint64    `json:"generation"`
	Hold       string    `json:"hold"`
	At         time.Time `json:"at"`
}

type SelfResumeRequest struct {
	Caller              string
	Control             File
	EarlierTransferHold bool
}

var ErrNotSelfResumable = errors.New("not self-resumable")

func DecideSelfResume(r SelfResumeRequest) (string, error) {
	f := r.Control
	refuse := func(why string) (string, error) {
		return "", fmt.Errorf("%w: %s", ErrNotSelfResumable, why)
	}
	if err := CheckTransferReady(f); err != nil {
		return refuse(err.Error())
	}
	o := f.Ownership
	switch {
	case o == nil:
		return refuse("the loop has no owning thread")
	case r.Caller == "":
		return refuse("no BB thread identifies the caller, so it cannot be the owning thread")
	case r.Caller != o.ThreadID:
		return refuse("only the thread that owns the loop (" + o.ThreadID + ") may clear its own hold")
	case !f.AwaitingUser:
		return refuse("the loop is not awaiting a person, so there is no hold of its own to clear")
	case f.Question != nil:
		return refuse("the loop is held on a question for a person (" + f.Question.Kind + ")")
	case f.EpisodeHold:
		return refuse("the loop is held because its error budget is spent")
	case len(f.BriefHold) > 0:
		return refuse("the loop is held on a brief whose delivery is unconfirmed")
	}
	h := f.AwaitingOrigin
	if h == nil {
		if r.EarlierTransferHold {
			return HoldOriginTransfer, nil
		}
		return refuse("the awaiting-user hold has no recorded origin, so it is a person's")
	}
	if h.Kind != HoldOriginTransfer && h.Kind != HoldOriginOwnerRequest {
		return refuse("the awaiting-user hold has an unknown origin")
	}
	if h.Thread != o.ThreadID || h.Generation != o.Generation {
		return refuse(fmt.Sprintf("the hold was recorded for %s at owner generation %d, and the loop is now owned by %s at generation %d", h.Thread, h.Generation, o.ThreadID, o.Generation))
	}
	return h.Kind, nil
}

func ApplySelfResume(f *File, hold string, at time.Time) {
	f.AwaitingUser, f.AwaitingOrigin = false, nil
	if !f.Paused && !f.Stop && !f.Completed {
		f.Note = ""
	}
	f.SelfResumed = &SelfResume{Thread: f.Ownership.ThreadID, Generation: f.Ownership.Generation, Hold: hold, At: at.UTC()}
}

func AwaitOrigin(wasAwaiting bool, prior *HoldOrigin, ownerThread bool, owner string, generation uint64, at time.Time) *HoldOrigin {
	switch {
	case !ownerThread:
		return nil
	case wasAwaiting:
		return prior
	case owner == "" || generation == 0:
		return nil
	}
	return &HoldOrigin{Kind: HoldOriginOwnerRequest, Thread: owner, Generation: generation, At: at.UTC()}
}

func TransferHold(wasAwaiting, takeOver bool) string {
	switch {
	case wasAwaiting:
		return TransferHoldKept
	case takeOver:
		return TransferHoldRelease
	}
	return TransferHoldTransfer
}

func FinishTransferHold(f *File, hold string, at time.Time) {
	switch hold {
	case TransferHoldRelease:
		f.AwaitingUser, f.AwaitingOrigin = false, nil
	case TransferHoldTransfer:
		if f.AwaitingUser && f.Ownership != nil {
			f.AwaitingOrigin = &HoldOrigin{Kind: HoldOriginTransfer, Thread: f.Ownership.ThreadID, Generation: f.Ownership.Generation, At: at.UTC()}
		}
	}
}
