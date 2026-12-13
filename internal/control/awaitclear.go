package control

import (
	"errors"
	"time"
)

var ErrNotAwaiting = errors.New("the loop is not waiting on a person, so there is no await-user hold to clear")

var ErrHoldChanged = errors.New("the await-user hold named by --since is not the one set now")

func HoldSince(f File) string {
	if !f.AwaitingUser || f.UpdatedAt.IsZero() {
		return ""
	}
	return f.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

func CheckHoldSince(f File, since string) error {
	if !f.AwaitingUser {
		return ErrNotAwaiting
	}
	at, err := time.Parse(time.RFC3339Nano, since)
	if since == "" || err != nil || f.UpdatedAt.IsZero() || !at.Equal(f.UpdatedAt) {
		return ErrHoldChanged
	}
	return nil
}

type AwaitClear struct {
	NoteCleared bool
	NewEpisode  bool
	Question    bool
	Briefs      []Brief
	Remaining   []string
}

func ClearAwaitUser(f *File) (AwaitClear, error) {
	if !f.AwaitingUser {
		return AwaitClear{Remaining: RemainingHolds(*f)}, ErrNotAwaiting
	}
	c := AwaitClear{NewEpisode: f.EpisodeHold, Question: f.Question != nil, Briefs: f.BriefHold}
	f.AwaitingUser, f.AwaitingOrigin = false, nil
	f.EpisodeHold, f.BriefHold, f.Question = false, nil, nil
	c.Remaining = RemainingHolds(*f)
	if len(c.Remaining) == 0 {
		c.NoteCleared, f.Note = f.Note != "", ""
	}
	return c, nil
}

func RemainingHolds(f File) []string {
	holds := []string{}
	for _, h := range []struct {
		on   bool
		word string
	}{
		{f.SupersededBy != "", "superseded"},
		{!f.Enabled, "turned off"},
		{f.Stop, "stop requested"},
		{f.Paused, "paused"},
		{f.AwaitingUser, "awaiting a person"},
		{f.Completed, "completed"},
	} {
		if h.on {
			holds = append(holds, h.word)
		}
	}
	return holds
}
