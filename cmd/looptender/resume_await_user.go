package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

const awaitOnlyNotPerson = "clearing an await-user hold is a person's step: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it (a variable that is present counts, even empty)"

func awaitOnlyResume(e env, cfg *config.Config, note string) int {
	if note != "" {
		e.errf("--note is not supported with --await-user-only; nothing changed")
		return exitUsage
	}
	dir := cfg.Loop.StateDir
	l, err := lock.Acquire(dir)
	if err != nil {
		return ownershipError(e, err)
	}
	defer l.Release()
	if err := checkTransferSources(cfg, false); err != nil {
		return ownershipError(e, err)
	}
	var cleared control.AwaitClear
	var held string
	newEpisode, endedQuestion := false, ""
	f, err := updateControlAnnotated(dir, "resume_await_user", func(f *control.File) error {
		cleared, held, newEpisode, endedQuestion = control.AwaitClear{}, "", false, ""
		if err := archivedRefusal(cfg, "resume", *f); err != nil {
			return err
		}
		if err := control.CheckTransferReady(*f); err != nil {
			return err
		}
		if !f.AwaitingUser {
			return fmt.Errorf("resume --await-user-only refused: %w; nothing changed. The loop is %s", control.ErrNotAwaiting, f.Summary())
		}
		if err := control.CheckOwner(*f, "", false); err != nil {
			return err
		}
		if err := checkHoldClearer(cfg, ""); err != nil {
			return fmt.Errorf("%w; nothing changed", err)
		}
		if err := cfg.CheckSources(); err != nil {
			return fmt.Errorf("resume --await-user-only refused: configuration changed or unavailable; reload it before resuming: %w", err)
		}
		now := time.Now().UTC()
		if err := resumeDeadlineRefusal(cfg, now); err != nil {
			return fmt.Errorf("resume --await-user-only refused; nothing changed: %w", err)
		}
		if err := resumeEpisode(dir, f.EpisodeHold, now, cfg.Loop.Errors.MaxReprompts, f.BriefHold...); err != nil {
			return fmt.Errorf("%w, so nothing was changed and the loop is still %s: %v", errEpisodeState, f.Summary(), err)
		}
		if f.Question != nil {
			endedQuestion = f.Question.ID
		}
		held = f.Note
		c, err := control.ClearAwaitUser(f)
		if err != nil {
			return err
		}
		cleared, newEpisode = c, c.NewEpisode
		return nil
	}, func(f control.File, c *incident.ControlChange) {
		c.Caller, c.NewEpisode = controlCaller(f), newEpisode
	}, suppliedRoutine(e.ctx))
	historyFailed := errors.Is(err, errControlHistory)
	if historyFailed {
		e.errf("warning: %v", err)
	}
	if err != nil && !historyFailed {
		e.errf("%v", err)
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		return exitFailed
	}
	recordQuestionEnded(dir, endedQuestion)
	if err := state.Append(dir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: "resume_await_user", Reason: f.Summary()}); err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "%s: %s\n", cfg.Loop.Name, f.Summary())
	for _, line := range awaitClearedLines(held, cleared) {
		fmt.Fprintln(e.stdout, line)
	}
	if historyFailed {
		return exitFailed
	}
	return exitOK
}

func awaitClearedLines(note string, c control.AwaitClear) []string {
	what := "a person cleared the await-user hold"
	if note = strings.TrimSpace(note); note != "" {
		what += " (" + note + ")"
	}
	lines := []string{what + "; nothing else was changed"}
	if c.NewEpisode {
		lines = append(lines, "a new error episode starts: the re-prompt and nudge counts start over; loop-wide limits are unchanged")
	}
	for _, b := range c.Briefs {
		lines = append(lines, fmt.Sprintf("the %s brief to %s is settled as delivered", strings.ReplaceAll(b.Action, "_", "-"), b.Target))
	}
	if len(c.Remaining) == 0 {
		return append(lines, "nothing else holds the loop: its next check decides what to send")
	}
	return append(lines, "the loop is still held: "+strings.Join(c.Remaining, ", ")+"; those holds and their note are kept. "+liftOthersHint(c.Remaining))
}

func liftOthersHint(remaining []string) string {
	switch {
	case slices.Contains(remaining, "superseded"):
		return "A superseded loop is not resumed; its successor carries the work"
	case slices.Equal(remaining, []string{"turned off"}):
		return "looptender enable turns supervision on"
	case slices.Contains(remaining, "turned off"):
		return "A person lifts the rest with looptender resume, and looptender enable turns supervision on"
	}
	return "A person lifts them with looptender resume"
}

func awaitHoldLine(ctl control.File, waiting, archived bool, cfgPath string) string {
	if !ctl.AwaitingUser || waiting || archived || ctl.SupersededBy != "" {
		return ""
	}
	line := "hold:      still set. An answer in the conversation does not lift it"
	if h := ctl.AwaitingOrigin; h == nil || ctl.Ownership == nil || h.Thread != ctl.Ownership.ThreadID || h.Generation != ctl.Ownership.Generation {
		line += ", and the loop's own session cannot"
	}
	line += ". A person lifts only this hold with `looptender resume --await-user-only -c " + shellQuote(cfgPath) + "` from an ordinary terminal, or with Resume… in Studio's Needs you, which also lifts any pause, stop or completion"
	others := control.RemainingHolds(ctl)
	others = slices.DeleteFunc(others, func(h string) bool { return h == "awaiting a person" })
	if len(others) > 0 {
		line += "; also held: " + strings.Join(others, ", ")
	}
	return line
}
