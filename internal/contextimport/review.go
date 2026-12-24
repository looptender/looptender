package contextimport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strings"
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
	ErrReviewChanged     = errors.New("the proposals changed since they were shown; review them again")
	ErrDigestRequired    = errors.New("accepting needs the digest shown with the proposal, so only what was shown is written")
	ErrMemoryUnread      = errors.New("some project memory could not be read, so what you accept cannot be checked against it; make every file and folder in project memory readable, then review again")
	ErrGroupSplit        = errors.New("this proposal is linked to others by supersedes or conflictsWith; they are accepted or rejected together, and one of them cannot be")
)

type Disposition struct {
	Name    string    `json:"name"`
	Digest  string    `json:"digest,omitempty"`
	Content string    `json:"content,omitempty"`
	State   string    `json:"state"`
	At      time.Time `json:"at"`
	Edited  bool      `json:"edited,omitempty"`
}

type ReviewFile struct {
	Version      int           `json:"version"`
	RunID        string        `json:"runId"`
	RequestedAt  *time.Time    `json:"requestedAt,omitempty"`
	SourceRef    string        `json:"sourceRef,omitempty"`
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
	Want     string
	Existing map[string]bool
	Now      time.Time
}

func PlanDigest(ds []Disposition) string {
	lines := make([]string, 0, len(ds))
	for _, d := range ds {
		lines = append(lines, d.Name+"\x00"+d.State+"\x00"+d.Content)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])[:16]
}

func PlanFor(check CheckResult, review ReviewFile, req ReviewRequest) ([]Disposition, error) {
	req.Want = ""
	ds, err := decide(check, review, req)
	return ds, err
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
	ds, err := decide(check, review, req)
	if err != nil {
		return nil, err
	}
	if req.Action != ActionReject && req.Want == "" {
		return nil, ErrDigestRequired
	}
	if req.Want != "" && req.Want != PlanDigest(ds) {
		return nil, ErrReviewChanged
	}
	return ds, nil
}

func decide(check CheckResult, review ReviewFile, req ReviewRequest) ([]Disposition, error) {
	if !req.Person {
		return nil, ErrReviewNotPerson
	}
	if req.Action != ActionReject && check.AcceptRefused() {
		return nil, ErrMemoryUnread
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
		return Disposition{Name: f.Name, Digest: f.Digest, Content: f.Content, State: DispositionAccepted, At: req.Now.UTC(), Edited: req.Edited && f.Name == req.Name}, nil
	}
	members := func(f Finding) ([]Finding, error) {
		if len(f.Group) == 0 {
			return []Finding{f}, nil
		}
		var out []Finding
		for _, name := range f.Group {
			m, ok := find(name)
			if !ok {
				return nil, ErrGroupSplit
			}
			if _, done := review.Of(name); done {
				return nil, ErrGroupSplit
			}
			out = append(out, m)
		}
		return out, nil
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
		group, err := members(f)
		if err != nil {
			return nil, err
		}
		var out []Disposition
		for _, m := range group {
			if req.Action == ActionReject {
				out = append(out, Disposition{Name: m.Name, Digest: m.Digest, Content: m.Content, State: DispositionRejected, At: req.Now.UTC()})
				continue
			}
			d, err := accept(m)
			if err != nil {
				if len(group) > 1 {
					return nil, ErrGroupSplit
				}
				return nil, err
			}
			out = append(out, d)
		}
		return out, nil
	case ActionAcceptRemaining:
		if len(review.Dispositions) == 0 {
			return nil, ErrReadOneFirst
		}
		skip := map[string]bool{}
		for _, f := range Remaining(check, review) {
			if req.Existing[f.Name] {
				skip[f.Name] = true
				for _, g := range f.Group {
					skip[g] = true
				}
			}
		}
		var out []Disposition
		for _, f := range Remaining(check, review) {
			if skip[f.Name] {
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
	RunWriting    RunState = "writing"
	RunNotSent    RunState = "not_sent"
	RunNotWritten RunState = "not_written"
	RunToReview   RunState = "to_review"
	RunReviewed   RunState = "reviewed"
)

type RunFacts struct {
	Delivered   bool
	NotSent     bool
	WokenSince  bool
	Manifest    bool
	Check       *CheckResult
	Review      ReviewFile
	RequestOpen bool
}

func StateOf(f RunFacts) RunState {
	switch {
	case !f.Manifest && f.RequestOpen && f.NotSent:
		return RunNotSent
	case !f.Manifest && f.RequestOpen && !f.Delivered:
		return RunRequested
	case !f.Manifest && f.RequestOpen && !f.WokenSince:
		return RunWriting
	case !f.Manifest:
		return RunNotWritten
	case f.Check == nil:
		return RunToReview
	case len(Remaining(*f.Check, f.Review)) > 0 || undetermined(*f.Check, f.Review):
		return RunToReview
	}
	return RunReviewed
}

func undetermined(check CheckResult, review ReviewFile) bool {
	if !check.AcceptRefused() {
		return false
	}
	for _, f := range check.Findings {
		if _, done := review.Of(f.Name); !done && slices.Contains(f.Reasons, ReasonUnknownReference) {
			return true
		}
	}
	return false
}

func Pending(s RunState) bool {
	return s == RunRequested || s == RunWriting || s == RunToReview
}
