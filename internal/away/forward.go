package away

import (
	"regexp"
	"time"
)

var printPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

const (
	MaxForwards       = 24
	UrgentReserve     = 6
	ForwardsPerMinute = 3
	NotesPerLoop      = 4
	NoteEvery         = time.Hour
	maxNoteLoops      = 64
)

const (
	NoteSent         = ""
	NoteLoopHour     = "loop_hour"
	NoteLoopAbsence  = "loop_absence"
	NoteTelegramFull = "telegram_limit"
)

type NoteUse struct {
	N  int       `json:"n"`
	At time.Time `json:"at"`
}

type Forwards struct {
	AllHeld  string    `json:"allHeld,omitempty"`
	Failed   int       `json:"failed,omitempty"`
	FailedAt time.Time `json:"failedAt,omitzero"`
	Sent     int       `json:"sent,omitempty"`
	MinuteAt time.Time `json:"minuteAt,omitzero"`
	MinuteN  int       `json:"minuteN,omitempty"`
	Folded   int       `json:"folded,omitempty"`

	Notes map[string]NoteUse `json:"notes,omitempty"`
}

func (f Forwards) valid(since time.Time) bool {
	if f.AllHeld != "" && !printPattern.MatchString(f.AllHeld) {
		return false
	}
	if f.Failed < 0 || f.FailedAt.IsZero() != (f.Failed == 0) {
		return false
	}
	if f.Sent < 0 || f.MinuteN < 0 || f.MinuteAt.IsZero() != (f.MinuteN == 0) || f.Folded < 0 {
		return false
	}
	if len(f.Notes) > maxNoteLoops {
		return false
	}
	for key, use := range f.Notes {
		if !keyPattern.MatchString(key) || use.N < 1 || use.N > NotesPerLoop || use.At.Before(since) {
			return false
		}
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

func (r Record) digestWithinHour(now time.Time) bool {
	next, ok := r.NextDigest()
	return ok && next.Sub(now) <= time.Hour
}

func ClaimForward(r Record, urgent bool, now time.Time) (Record, bool) {
	f := Forwards{}
	if r.Forwards != nil {
		f = *r.Forwards
	}
	minute := now.Truncate(time.Minute)
	if !f.MinuteAt.Equal(minute) {
		f.MinuteAt, f.MinuteN = minute, 0
	}
	allowed := f.Sent < MaxForwards-UrgentReserve && f.MinuteN < ForwardsPerMinute
	if urgent {
		allowed = f.Sent < MaxForwards || !r.digestWithinHour(now)
	}
	if !allowed {
		if f.MinuteN == 0 {
			f.MinuteAt = time.Time{}
		}
		f.Folded++
		next := NoteHeld(r, now)
		next.Forwards = &f
		return next, false
	}
	f.Sent++
	f.MinuteN++
	next := r
	next.Forwards = &f
	next.ChangedAt, next.Generation = now, r.Generation+1
	return next, true
}

func (r Record) ForwardsFolded() int {
	if r.Forwards == nil {
		return 0
	}
	return r.Forwards.Folded
}

func (r Record) FoldedToDigest() bool {
	return r.DigestEvery() != DigestOff
}

func ClaimNote(r Record, key string, now time.Time) (Record, string) {
	f := Forwards{}
	if r.Forwards != nil {
		f = *r.Forwards
	}
	use := f.Notes[key]
	minute := now.Truncate(time.Minute)
	if !f.MinuteAt.Equal(minute) {
		f.MinuteAt, f.MinuteN = minute, 0
	}
	why := NoteSent
	switch {
	case !keyPattern.MatchString(key), use.N >= NotesPerLoop:
		why = NoteLoopAbsence
	case use.N > 0 && now.Sub(use.At) < NoteEvery:
		why = NoteLoopHour
	case len(f.Notes) >= maxNoteLoops && use.N == 0:
		why = NoteLoopAbsence
	case f.Sent >= MaxForwards-UrgentReserve || f.MinuteN >= ForwardsPerMinute:
		why = NoteTelegramFull
	}
	if why != NoteSent {
		if f.MinuteN == 0 {
			f.MinuteAt = time.Time{}
		}
		if why == NoteTelegramFull {
			f.Folded++
		}
		next := NoteHeld(r, now)
		next.Forwards = &f
		return next, why
	}
	notes := make(map[string]NoteUse, len(f.Notes)+1)
	for k, v := range f.Notes {
		notes[k] = v
	}
	notes[key] = NoteUse{N: use.N + 1, At: now}
	f.Notes = notes
	f.Sent++
	f.MinuteN++
	next := r
	next.Forwards = &f
	next.ChangedAt, next.Generation = now, r.Generation+1
	return next, NoteSent
}

func (r Record) NotesSent() (notes, loops int) {
	if r.Forwards == nil {
		return 0, 0
	}
	for _, use := range r.Forwards.Notes {
		notes += use.N
		loops++
	}
	return notes, loops
}
