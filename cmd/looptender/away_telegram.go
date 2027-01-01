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

const telegramAfkUsage = "Send /afk, /afk quiet or /afk routine, optionally with a length such as /afk --24h or /afk routine 3h (12 hours without one, at most 24). /back ends away mode."

const telegramDashes = "-\u2012\u2013\u2014\u2015\u2212"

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
			d, err := time.ParseDuration(strings.TrimLeft(word, telegramDashes))
			if err != nil || d <= 0 || length != 0 {
				return "", 0, errors.New(telegramAfkUsage)
			}
			length = d
		}
	}
	return level, length, nil
}

type telegramAfkStart struct {
	plan  awayStartPlan
	dir   string
	cur   *away.Record
	loops []awayLoopRef
}

func telegramAfk(ctx context.Context, registryDir, args string) string {
	s, reply := telegramAfkPlan(registryDir, args)
	if reply != "" {
		return reply
	}
	return telegramAfkRun(ctx, s)
}

func telegramSameAsChecked(checked *away.Record, now time.Time) func(*away.Record) bool {
	return func(cur *away.Record) bool {
		was := checked != nil && checked.Standing(now)
		is := cur != nil && cur.Standing(now)
		if !was || !is {
			return was == is
		}
		return cur.ID == checked.ID && cur.Level == checked.Level && slices.Equal(cur.Extras, checked.Extras) && slices.Equal(cur.Scope, checked.Scope)
	}
}

func telegramAfkPlan(registryDir, args string) (telegramAfkStart, string) {
	if !awayByPerson() {
		return telegramAfkStart{}, "Refused: this poller runs inside an agent's session, so it cannot start away mode. Nothing changed."
	}
	level, length, err := parseTelegramAfk(args)
	if err != nil {
		return telegramAfkStart{}, err.Error()
	}
	if length > away.TelegramMax {
		return telegramAfkStart{}, "Refused: from Telegram, away mode lasts at most 24 hours. Nothing changed."
	}
	dir, err := awayDir()
	if err != nil {
		return telegramAfkStart{}, "Refused: the away state could not be reached. Nothing changed."
	}
	loops, err := awayLoops(registryDir)
	if err != nil {
		return telegramAfkStart{}, "Refused: the loop list could not be read. Nothing changed."
	}
	now := awayNow().UTC()
	cur, loadErr := away.Load(dir)
	if loadErr != nil && !errors.Is(loadErr, away.ErrUnreadable) {
		return telegramAfkStart{}, "Refused: the away state could not be read. Nothing changed."
	}
	var scopes []string
	var known []away.Project
	if cur != nil && cur.Standing(now) {
		if !slices.Contains([]string{away.Quiet, away.Routine}, cur.Level) {
			return telegramAfkStart{}, fmt.Sprintf("Refused: away mode is at %s, which is changed only at the device. /back ends it. Nothing changed.", awayLevelText(*cur))
		}
		if level == "" {
			level = cur.Level
		}
		if slices.Index(away.Levels, level) > slices.Index(away.Levels, cur.Level) {
			return telegramAfkStart{}, "Refused: raising the level is done only at the device. Nothing changed."
		}
		scopes, known = cur.Scope, cur.Projects
	} else {
		p, err := away.LoadPhoneScope(dir)
		switch {
		case err != nil:
			return telegramAfkStart{}, "Refused: the saved phone scope could not be read. Save it again at the device with `looptender away phone-scope`. Nothing changed."
		case p == nil:
			return telegramAfkStart{}, "Refused: no phone scope is saved, so Telegram cannot say what away mode would cover. Save one at the device with `looptender away phone-scope`. Nothing changed."
		}
		scopes, known = p.Scope, p.Projects
	}
	plan, err := awayPlanStartBy(away.CheckTelegram, cur, level, nil, "", scopes, known, loops, time.Time{}, length, now)
	if err != nil {
		return telegramAfkStart{}, "Refused: " + telegramAwayReason(err) + ". Nothing changed."
	}
	plan.same = telegramSameAsChecked(cur, now)
	return telegramAfkStart{plan: plan, dir: dir, cur: cur, loops: loops}, ""
}

func telegramAfkRun(ctx context.Context, s telegramAfkStart) string {
	res, err := awayRunStart(ctx, s.plan, s.dir, telegramNoPresence{})
	var refusedPresence *awayPresenceRefused
	switch {
	case errors.As(err, &refusedPresence):
		return strings.TrimSpace("Refused: no channel is set up to tell you that away mode started. Nothing changed. " + awayUnusedCount(len(s.plan.unused)))
	case errors.Is(err, errAwayChangedMeanwhile):
		return "Refused: away mode changed while this was being checked. Send /afk again. Nothing changed."
	case err != nil && res.record == nil:
		return "Refused: the away state could not be changed. Nothing changed."
	case err != nil:
		return "Away mode may have changed, but the notice could not be settled. Check `looptender away status` at the device."
	case res.unseen:
		return "Away mode ended at once: no channel accepted the start notice."
	}
	return strings.TrimSpace(telegramAwayText(*res.record, s, res.extended) + "\n" + awayUnusedCount(len(s.plan.unused)))
}

func telegramAwayReason(err error) string {
	switch {
	case errors.Is(err, away.ErrTooLong):
		return "that is past the most this absence may last (from Telegram, 24 hours from its start)"
	case errors.Is(err, away.ErrUntil):
		return "the length must be at least 5 minutes"
	case errors.Is(err, errAwayLoopNameShared):
		return "a loop name in the scope is used in more than one project; change the phone scope at the device"
	case errors.Is(err, errAwayNoLoopMatches):
		return "a name in the scope no longer matches a registered loop; change the phone scope at the device"
	}
	return "the start was not accepted"
}

func telegramAwayText(r away.Record, s telegramAfkStart, extended bool) string {
	where := "at the device"
	if r.By.Check == away.CheckTelegram {
		where = "from Telegram"
	}
	projects := map[string]bool{}
	scoped := awayInScope(r, s.loops)
	for _, l := range scoped {
		projects[l.key] = true
	}
	verb := "Away"
	if extended {
		verb = "Still away"
	}
	text := fmt.Sprintf("%s, %s, until %s · started %s %s · %s · %s", verb, awayLevelText(r), r.End().Local().Format("Mon 2 Jan 15:04"), where, r.Since.Local().Format("15:04"), awayCount(len(projects), "project", "projects"), awayLoopCount(len(scoped)))
	if note := telegramEndNote(r, s, extended); note != "" {
		text += "\n" + note
	}
	return text
}

func telegramEndNote(r away.Record, s telegramAfkStart, extended bool) string {
	if !extended || s.cur == nil {
		return ""
	}
	length, plain := s.plan.start.For, s.plan.start.For <= 0
	if plain {
		length = away.TelegramDefault
	}
	fromTelegram := r.By.Check == away.CheckTelegram
	most := away.MaxFor(r.Level)
	if fromTelegram {
		most = away.TelegramMax
	}
	cut := r.End().Before(s.plan.now.Add(length))
	atLimit := !r.End().Before(r.Since.Add(most))
	stayed := r.End().Equal(s.cur.End())
	why := ""
	switch {
	case cut && atLimit && fromTelegram:
		why = "an absence started from Telegram ends at most 24 hours after its start. For longer, send /back, then /afk --24h, or extend it at the device."
	case cut && atLimit:
		why = fmt.Sprintf("this absence ends at most %d hours after its start. For longer, send /back, then /afk --24h.", int(most/time.Hour))
	case cut && fromTelegram && plain:
		why = "without a length, /afk reaches at most 12 hours after the start. /afk --24h reaches at most 24 hours after it."
	case stayed:
		why = "it already ends then or later."
	default:
		return ""
	}
	if stayed {
		return "The end did not move: " + why
	}
	return "Cut short: " + why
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
		return "Away state unknown: the away record could not be read, so it hands over nothing."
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
	for _, n := range awayTellReturn(ctx, *r, s, registryDir) {
		if n.Channel == "Telegram" && n.Reached {
			return ""
		}
	}
	return fmt.Sprintf("Back: away mode ended at %s (%s). %d need you, %d decided, %d failed.", r.EndedAt.Local().Format("15:04"), awayLevelText(*r), s.Counts.NeedsYou, s.Counts.Decided, s.Counts.Failed)
}
