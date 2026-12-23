package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
)

const (
	awayNoteSent       = "sent"
	awayNoteAgain      = "already_queued"
	awayNoteLane       = "lane"
	awayNoteHeld       = "loop_held"
	awayNoteUnchecked  = "loop_unchecked"
	awayNoteNoTelegram = "no_telegram"
	awayNoteEnded      = "away_ended"
	awayNoteUnrecorded = "unrecorded"
	awayNoteFailed     = "not_confirmed"
	awayNoteBroken     = "telegram_broken"
)

var awayNoteTexts = map[string]string{
	awayNoteSent:          "a note went to the person's phone: \"a loop has an urgent question\", with no text and no names",
	awayNoteAgain:         "no new note: the same question was already queued",
	awayNoteLane:          "no note: a lane asks its coordinator, which decides whether to send one",
	awayNoteHeld:          "no note: this loop is stopped, paused, held, complete or not enabled, and its own notices cover that",
	awayNoteUnchecked:     "no note: this loop's controls could not be read",
	awayNoteNoTelegram:    "no note: Telegram is not paired on this device",
	awayNoteEnded:         "no note: the absence ended",
	awayNoteUnrecorded:    "no note: the note could not be counted, so it was not sent",
	awayNoteFailed:        "Telegram did not confirm the note; it is not sent again and is counted with the unconfirmed notices",
	awayNoteBroken:        "no note: the Telegram pairing or token on this device cannot be used, so nothing was sent; it is counted with the unconfirmed notices",
	away.NoteLoopHour:     "no note: this loop sent one within the hour; it is counted in the next digest",
	away.NoteLoopAbsence:  "no note: this loop has sent its 4 notes for this absence; it is counted in the next digest",
	away.NoteTelegramFull: "no note: the Telegram limit for this absence or this minute is reached; it is counted in the next digest",
}

func awayUrgentNote(parent context.Context, cfg *config.Config, absence string, again bool) string {
	if again {
		return awayNoteAgain
	}
	if os.Getenv(nativelane.EnvLaneID) != "" {
		return awayNoteLane
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return awayNoteUnchecked
	}
	if hold, _ := away.HoldOf(ctl); hold != "" || ctl.Completed || !ctl.Enabled {
		return awayNoteHeld
	}
	tg, state, ok := awayTelegramForward()
	if !ok {
		return awayNoteNoTelegram
	}
	dir, err := awayDir()
	if err != nil {
		return awayNoteUnrecorded
	}
	now := awayNow().UTC()
	if state.CannotSend() {
		if r, err := away.Load(dir); err != nil || r == nil || r.ID != absence || !r.Standing(now) || !r.InScope(awayNoteProject(cfg), cfg.Loop.Name) {
			return awayNoteEnded
		}
		if !awayNoteUnsent(dir, absence, now) {
			return awayNoteUnrecorded
		}
		return awayNoteBroken
	}
	why, id, level := awayNoteEnded, "", ""
	key := awayLoopKey(cfg.Loop)
	project := awayNoteProject(cfg)
	_, err = away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != absence || !cur.Standing(now) || !cur.InScope(project, cfg.Loop.Name) {
			return away.Change{}, nil
		}
		next, claim := away.ClaimNote(*cur, key, now)
		why, id, level = claim, cur.ID, cur.Level
		return away.Change{Next: &next}, nil
	})
	if err != nil {
		return awayNoteUnrecorded
	}
	if why != away.NoteSent {
		return why
	}
	queued, _ := awayQueued(id)
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	if tg.Send(ctx, awayNeedsNotice{Level: level, Needs: "urgent", Waiting: len(queued)}) == nil {
		return awayNoteSent
	}
	_, _ = away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != id || !cur.Active() {
			return away.Change{}, nil
		}
		next := away.NoteForwardFailed(*cur, now)
		return away.Change{Next: &next}, nil
	})
	return awayNoteFailed
}

func awayNoteProject(cfg *config.Config) string {
	_, _, project := awayProjectOf(cfg.Loop)
	return project
}

func awayNotesText(notes, loops int) string {
	noun, from := "notes", "loops"
	if notes == 1 {
		noun = "note"
	}
	if loops == 1 {
		from = "loop"
	}
	return fmt.Sprintf("urgent %s: %d from %d %s (at most 1 a loop an hour and %d a loop an absence)", noun, notes, loops, from, away.NotesPerLoop)
}
