package away

import (
	"regexp"
	"time"
)

var printPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Forwards struct {
	AllHeld  string    `json:"allHeld,omitempty"`
	Failed   int       `json:"failed,omitempty"`
	FailedAt time.Time `json:"failedAt,omitzero"`
}

func (f Forwards) valid(since time.Time) bool {
	if f.AllHeld != "" && !printPattern.MatchString(f.AllHeld) {
		return false
	}
	if f.Failed < 0 || f.FailedAt.IsZero() != (f.Failed == 0) {
		return false
	}
	return f.FailedAt.IsZero() || !f.FailedAt.Before(since)
}

func (r Record) AllHeldSent(print string) bool {
	return r.Forwards != nil && print != "" && r.Forwards.AllHeld == print
}

func NoteAllHeld(r Record, print string, now time.Time) Record {
	next := r
	f := Forwards{}
	if r.Forwards != nil {
		f = *r.Forwards
	}
	f.AllHeld = print
	next.Forwards = &f
	next.ChangedAt, next.Generation = now, r.Generation+1
	return next
}

func NoteForwardFailed(r Record, now time.Time) Record {
	next := r
	f := Forwards{}
	if r.Forwards != nil {
		f = *r.Forwards
	}
	f.Failed++
	f.FailedAt = now
	next.Forwards = &f
	next.ChangedAt, next.Generation = now, r.Generation+1
	return next
}

func (r Record) ForwardsFailed() (int, time.Time) {
	if r.Forwards == nil {
		return 0, time.Time{}
	}
	return r.Forwards.Failed, r.Forwards.FailedAt
}
