package away

import "time"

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
