package nativelane

import "time"

func LastActivity(f File) (at time.Time, finished bool) {
	for _, l := range f.Lanes {
		if l.lastStart().After(at) {
			at, finished = l.lastStart(), false
		}
		if (l.State == Settled || l.State == NoHandoff) && l.SettledAt != nil && !l.SettledAt.Before(at) {
			at, finished = *l.SettledAt, true
		}
	}
	return at, finished
}

func SettledTime(ended, spawned, now time.Time) time.Time {
	if ended.IsZero() || ended.After(now) || ended.Before(spawned) {
		return now.UTC()
	}
	return ended.UTC()
}

func LastChange(f File) (at time.Time) {
	for _, l := range f.Lanes {
		if l.lastStart().After(at) {
			at = l.lastStart()
		}
		if l.SettledAt != nil && l.SettledAt.After(at) {
			at = *l.SettledAt
		}
	}
	return at
}

func OutcomesKnown(f File) bool {
	for _, l := range f.Lanes {
		if l.State != Running && !l.Finished() {
			return false
		}
	}
	return true
}
