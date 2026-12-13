package contextimport

import (
	"errors"
	"sort"
	"time"
)

const (
	DispositionAccepted = "accepted"
	DispositionRejected = "rejected"

	ActionAccept          = "accept"
	ActionReject          = "reject"
	ActionAcceptRemaining = "accept-remaining"
)

var (
	ErrReviewNotPerson   = errors.New("reviewing imported proposals is a person's step: run it from an ordinary terminal outside BB, with no supervised-loop marker, or use Studio")
	ErrUnknownProposal   = errors.New("no such proposal in this import")
	ErrAlreadyDecided    = errors.New("this proposal already has a disposition")
	ErrNotAcceptable     = errors.New("this proposal did not pass import check; it can only be rejected")
	ErrReadOneFirst      = errors.New("accept all remaining is offered only after at least one proposal has been read and decided")
	ErrNothingRemaining  = errors.New("no proposals remain to review")
	ErrNoteNameCollision = errors.New("a memory note with this name already exists; rename the proposal and run import check again")
)

type Disposition struct {
	Name   string    `json:"name"`
	Digest string    `json:"digest,omitempty"`
	State  string    `json:"state"`
	At     time.Time `json:"at"`
	Edited bool      `json:"edited,omitempty"`
}

type ReviewFile struct {
	Version      int           `json:"version"`
	RunID        string        `json:"runId"`
	Dispositions []Disposition `json:"dispositions"`
}

func (r ReviewFile) Of(name string) (Disposition, bool) {
	for _, d := range r.Dispositions {
		if d.Name == name {
			return d, true
		}
	}
	return Disposition{}, false
}

type ReviewRequest struct {
	Person   bool
	Action   string
	Name     string
	Edited   bool
	Existing map[string]bool
	Now      time.Time
}

func Remaining(check CheckResult, review ReviewFile) []Finding {
	var out []Finding
	for _, f := range check.Findings {
		if _, done := review.Of(f.Name); !done && f.Status == StatusOK {
			out = append(out, f)
		}
	}
	return out
}

func DecideReview(check CheckResult, review ReviewFile, req ReviewRequest) ([]Disposition, error) {
	if !req.Person {
		return nil, ErrReviewNotPerson
	}
	find := func(name string) (Finding, bool) {
		for _, f := range check.Findings {
			if f.Name == name {
				return f, true
			}
		}
		return Finding{}, false
	}
	accept := func(f Finding) (Disposition, error) {
		if f.Status != StatusOK {
			return Disposition{}, ErrNotAcceptable
		}
		if req.Existing[f.Name] {
			return Disposition{}, ErrNoteNameCollision
		}
		return Disposition{Name: f.Name, Digest: f.Digest, State: DispositionAccepted, At: req.Now.UTC(), Edited: req.Edited}, nil
	}
	switch req.Action {
	case ActionAccept, ActionReject:
		f, ok := find(req.Name)
		if !ok {
			return nil, ErrUnknownProposal
		}
		if _, done := review.Of(f.Name); done {
			return nil, ErrAlreadyDecided
		}
		if req.Action == ActionReject {
			return []Disposition{{Name: f.Name, Digest: f.Digest, State: DispositionRejected, At: req.Now.UTC()}}, nil
		}
		d, err := accept(f)
		if err != nil {
			return nil, err
		}
		return []Disposition{d}, nil
	case ActionAcceptRemaining:
		if len(review.Dispositions) == 0 {
			return nil, ErrReadOneFirst
		}
		var out []Disposition
		for _, f := range Remaining(check, review) {
			if req.Existing[f.Name] {
				continue
			}
			d, _ := accept(f)
			out = append(out, d)
		}
		if len(out) == 0 {
			return nil, ErrNothingRemaining
		}
		return out, nil
	}
	return nil, errors.New("unknown review action")
}

func Apply(review ReviewFile, ds []Disposition) ReviewFile {
	review.Version = Version
	review.Dispositions = append(append([]Disposition(nil), review.Dispositions...), ds...)
	sort.SliceStable(review.Dispositions, func(i, j int) bool { return review.Dispositions[i].Name < review.Dispositions[j].Name })
	return review
}

type RunState string

const (
	RunRequested  RunState = "requested"
	RunNotWritten RunState = "not_written"
	RunToReview   RunState = "to_review"
	RunReviewed   RunState = "reviewed"
)

type RunFacts struct {
	Delivered   bool
	Manifest    bool
	Check       *CheckResult
	Review      ReviewFile
	RequestOpen bool
}

func StateOf(f RunFacts) RunState {
	switch {
	case !f.Manifest && f.RequestOpen && !f.Delivered:
		return RunRequested
	case !f.Manifest:
		return RunNotWritten
	case f.Check == nil:
		return RunToReview
	case len(Remaining(*f.Check, f.Review)) > 0:
		return RunToReview
	}
	return RunReviewed
}

func Pending(s RunState) bool {
	return s == RunRequested || s == RunToReview
}
