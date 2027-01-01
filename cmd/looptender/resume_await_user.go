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

var awaitOnlyChecked = func(string) {}

func awaitOnlyResume(e env, cfg *config.Config, note, since string) int {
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
	awaitOnlyChecked(dir)
	var cleared control.AwaitClear
	var held string
	newEpisode, endedQuestion, renewal := false, "", ""
	f, err := updateControlAnnotated(dir, "resume_await_user", func(f *control.File) error {
		cleared, held, newEpisode, endedQuestion, renewal = control.AwaitClear{}, "", false, "", ""
		if err := archivedRefusal(cfg, "resume", *f); err != nil {
			return err
		}
		if err := control.CheckTransferReady(*f); err != nil {
			return err
		}
		if !f.AwaitingUser {
			return fmt.Errorf("resume --await-user-only refused: %w; nothing changed. The loop is %s", control.ErrNotAwaiting, f.Summary())
		}
		if err := control.CheckHoldSince(*f, since); err != nil {
			return fmt.Errorf("resume --await-user-only refused: %w; nothing changed. %s", err, currentHoldText(*f, cfg.Path()))
		}
		if err := control.CheckOwner(*f, "", false); err != nil {
			return err
		}
		if err := checkHoldClearer(cfg, ""); err != nil {
			return fmt.Errorf("%w; nothing changed", err)
		}
		now := time.Now().UTC()
		if err := resumeDeadlineRefusal(cfg, now); err != nil {
			return fmt.Errorf("resume --await-user-only refused; nothing changed: %w", err)
		}
		if err := state.DropLimitAnswer(dir); err != nil {
			return fmt.Errorf("resume --await-user-only refused: an earlier answer to treat an error as a limit could not be removed: %w; the loop is still %s", err, f.Summary())
		}
		if err := resumeEpisode(dir, f.EpisodeHold, now, cfg.Loop.Errors.MaxReprompts, f.BriefHold...); err != nil {
			return fmt.Errorf("%w, so nothing was changed and the loop is still %s: %v", errEpisodeState, f.Summary(), err)
		}
		var err error
		if renewal, err = renewProgressLimit(cfg, *f, replyByPerson, now); err != nil {
			return fmt.Errorf("resume --await-user-only refused: %w; the loop is still %s", err, f.Summary())
		}
		if err := releaseCopyHold(dir, replyByPerson); err != nil {
			return fmt.Errorf("resume --await-user-only refused: %w; the loop is still %s", err, f.Summary())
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
		c.Caller, c.NewEpisode = recordedCaller(f), newEpisode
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
	if renewal != "" {
		fmt.Fprintln(e.stdout, renewal)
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

func awaitOnlyCommand(f control.File, cfgPath string) string {
	return "looptender resume --await-user-only --since " + control.HoldSince(f) + " -c " + shellQuote(cfgPath)
}

func currentHoldText(f control.File, cfgPath string) string {
	text := "The hold set now is from " + control.HoldSince(f)
	if note := strings.TrimSpace(f.Note); note != "" {
		text += " (" + note + ")"
	}
	return text + "; check it with looptender status, and clear that one with: " + awaitOnlyCommand(f, cfgPath)
}

const awaitStaysText = "This loop stays on hold after the question is answered. It continues when the hold is cleared."

func awaitHeldFor(stateDir string, ctl control.File, now time.Time) string {
	if !ctl.AwaitingUser {
		return ""
	}
	tl := readTimeline(stateDir, now, defaultStaleAfter, incident.MaxRecords+dockMaxDeliveries, timelineFilter{})
	at, prefix := ctl.UpdatedAt, "for at least "
	if h := dockHoldFromTimeline(&tl); h != nil && !h.At.IsZero() {
		at, prefix = h.At, "for "
	}
	if at.IsZero() || now.Sub(at) < time.Minute {
		return ""
	}
	return prefix + dockSpan(now.Sub(at))
}

func awaitHoldLine(ctl control.File, waiting, archived bool, cfgPath, heldFor string) string {
	if !ctl.AwaitingUser || waiting || archived || ctl.SupersededBy != "" || control.HoldSince(ctl) == "" {
		return ""
	}
	if heldFor != "" {
		heldFor = ", " + heldFor
	}
	return "hold:      still set" + heldFor + "; an answer in the conversation does not lift it, and the loop continues when the hold is cleared. Clear only this hold: " + awaitOnlyCommand(ctl, cfgPath)
}
