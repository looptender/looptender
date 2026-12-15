package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
)

const telegramAfkUsage = "Send /afk, /afk quiet or /afk routine, optionally with a length such as /afk routine 3h (at most 12 hours from Telegram). /back ends away mode."

type telegramNoPresence struct{}

var errTelegramNoPresence = errors.New("a start from Telegram cannot ask for Touch ID or the password at the device")

func (telegramNoPresence) Available() error { return errTelegramNoPresence }

func (telegramNoPresence) Ask(context.Context, presenceRequest) (presenceReply, error) {
	return presenceReply{}, errTelegramNoPresence
}

func parseTelegramAfk(args string) (string, time.Duration, error) {
	level, length := "", time.Duration(0)
	for _, word := range strings.Fields(strings.ToLower(args)) {
		switch {
		case word == away.Quiet || word == away.Routine:
			if level != "" {
				return "", 0, errors.New(telegramAfkUsage)
			}
			level = word
		case slices.Contains(away.Levels, word):
			return "", 0, fmt.Errorf("%s is set only at the device, with Touch ID or the password. From Telegram, /afk starts or extends Quiet or Routine", strings.ToUpper(word[:1])+word[1:])
		default:
			d, err := time.ParseDuration(word)
			if err != nil || d <= 0 || length != 0 {
				return "", 0, errors.New(telegramAfkUsage)
			}
			length = d
		}
	}
	return level, length, nil
}

func telegramAfk(ctx context.Context, registryDir, args string) string {
	if !awayByPerson() {
		return "Refused: this poller runs inside an agent's session, so it cannot start away mode. Nothing changed."
	}
	level, length, err := parseTelegramAfk(args)
	if err != nil {
		return err.Error()
	}
	if length > away.TelegramMax {
		return "Refused: from Telegram, away mode lasts at most 12 hours. Nothing changed."
	}
	dir, err := awayDir()
	if err != nil {
		return "Refused: the away state could not be reached. Nothing changed."
	}
	loops, err := awayLoops(registryDir)
	if err != nil {
		return "Refused: the loop list could not be read. Nothing changed."
	}
	now := awayNow().UTC()
	cur, loadErr := away.Load(dir)
	if loadErr != nil && !errors.Is(loadErr, away.ErrUnreadable) {
		return "Refused: the away state could not be read. Nothing changed."
	}
	var scopes []string
	var known []away.Project
	if cur != nil && cur.Standing(now) {
		if !slices.Contains([]string{away.Quiet, away.Routine}, cur.Level) {
			return fmt.Sprintf("Refused: away mode is at %s, which is changed only at the device. /back ends it. Nothing changed.", awayLevelText(*cur))
		}
		if level == "" {
			level = cur.Level
		}
		if slices.Index(away.Levels, level) > slices.Index(away.Levels, cur.Level) {
			return "Refused: raising the level is done only at the device. Nothing changed."
		}
		scopes, known = cur.Scope, cur.Projects
	} else {
		p, err := away.LoadPhoneScope(dir)
		switch {
		case err != nil:
			return "Refused: the saved phone scope could not be read. Save it again at the device with `looptender away phone-scope`. Nothing changed."
		case p == nil:
			return "Refused: no phone scope is saved, so Telegram cannot say what away mode would cover. Save one at the device with `looptender away phone-scope`. Nothing changed."
		}
		scopes, known = p.Scope, p.Projects
	}
	plan, err := awayPlanStart(cur, level, nil, "", scopes, known, loops, time.Time{}, length, now)
	if err == nil {
		plan.start.By.Check = away.CheckTelegram
		plan.result, _, err = away.Begin(cur, plan.start, now)
	}
	if err != nil {
		return "Refused: " + telegramAwayReason(err) + ". Nothing changed."
	}
	res, err := awayRunStart(ctx, plan, dir, telegramNoPresence{})
	var refusedPresence *awayPresenceRefused
	switch {
	case errors.As(err, &refusedPresence):
		return "Refused: no channel is set up to tell you that away mode started. Nothing changed."
	case err != nil && res.record == nil:
		return "Refused: the away state could not be changed. Nothing changed."
	case err != nil:
		return "Away mode may have changed, but the notice could not be settled. Check `looptender away status` at the device."
	case res.unseen:
		return "Away mode ended at once: no channel accepted the start notice."
	}
	return telegramAwayText(*res.record, cur, res.extended, loops)
}

func telegramAwayReason(err error) string {
	switch {
	case errors.Is(err, away.ErrTooLong):
		return "that is past the most this absence may last (from Telegram, 12 hours from its start)"
	case errors.Is(err, away.ErrUntil):
		return "the length must be at least 5 minutes"
	case strings.Contains(err.Error(), "more than one project"):
		return "a loop name in the scope is used in more than one project; change the phone scope at the device"
	case strings.Contains(err.Error(), "no registered loop matches"):
		return "a name in the scope no longer matches a registered loop; change the phone scope at the device"
	}
	return "the start was not accepted"
}

func telegramAwayText(r away.Record, before *away.Record, extended bool, loops []awayLoopRef) string {
	where := "at the device"
	if r.By.Check == away.CheckTelegram {
		where = "from Telegram"
	}
	projects := map[string]bool{}
	scoped := awayInScope(r, loops)
	for _, l := range scoped {
		projects[l.key] = true
	}
	verb := "Away"
	if extended {
		verb = "Still away"
	}
	text := fmt.Sprintf("%s, %s, until %s · started %s %s · %d projects · %d loops", verb, awayLevelText(r), r.End().Local().Format("15:04"), where, r.Since.Local().Format("15:04"), len(projects), len(scoped))
	if extended && before != nil && r.End().Equal(before.End()) {
		if r.By.Check == away.CheckTelegram {
			text += "\nThe end did not move: an absence started from Telegram ends at most 12 hours after its start."
		} else {
			text += "\nThe end did not move: it already ends later than that."
		}
	}
	return text
}

func telegramBack(ctx context.Context, registryDir string) string {
	dir, err := awayDir()
	if err != nil {
		return "The away state could not be reached. Run `looptender back` at the device."
	}
	now := awayNow().UTC()
	r, ended, err := awayEndNow(dir, away.EndPerson, now)
	switch {
	case errors.Is(err, away.ErrUnreadable):
		return "Not away: the away record could not be read, so it counts as ended."
	case errors.Is(err, errAwayNotAway):
		return "Not away."
	case err != nil:
		return "The away state could not be changed. Run `looptender back` at the device."
	case !ended:
		return "Not away: that absence had already ended."
	}
	s, built := awayBuildSummaryWithin(ctx, *r, registryDir, now)
	if !built {
		return "Back: away mode ended. The summary could not be read in time; run `looptender away summary` at the device."
	}
	awayTellReturn(ctx, *r, s, registryDir)
	return ""
}
