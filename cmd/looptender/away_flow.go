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

type awayStartPlan struct {
	start    away.Start
	channels []awayChannel
	unused   []string
	loops    []awayLoopRef
	now      time.Time
	level    string
	result   away.Record
	same     func(cur *away.Record) bool
}

type awayStartResult struct {
	record    *away.Record
	extended  bool
	results   []awayNoticed
	accepted  bool
	noChannel bool
	unseen    bool
}

type awayPresenceRefused struct {
	cause  error
	level  string
	unused []string
}

func (e *awayPresenceRefused) Error() string {
	if e.level == away.Extended {
		return fmt.Sprintf("Extended needs the Touch ID or password check at the device, and it did not confirm (%v); nothing changed", cloudPresenceError(e.cause))
	}
	why := "no channel is set up to tell you (a Telegram pairing, or a report channel on a loop in scope)"
	if len(e.unused) > 0 {
		why = "no channel can be used to tell you (" + "t" + strings.TrimSuffix(strings.TrimPrefix(awayUnusedNote(e.unused), "T"), ".") + ")"
	}
	return fmt.Sprintf("%s, so the start notice would reach nobody, and the Touch ID or password check did not confirm it (%v); nothing changed", why, cloudPresenceError(e.cause))
}

func awayPlanStart(cur *away.Record, level string, extras []string, digest string, scopes []string, known []away.Project, loops []awayLoopRef, until time.Time, length time.Duration, now time.Time) (awayStartPlan, error) {
	return awayPlanStartBy(away.CheckSession, cur, level, extras, digest, scopes, known, loops, until, length, now)
}

func awayPlanStartBy(check string, cur *away.Record, level string, extras []string, digest string, scopes []string, known []away.Project, loops []awayLoopRef, until time.Time, length time.Duration, now time.Time) (awayStartPlan, error) {
	projects, err := awayCheckScopes(scopes, loops, known)
	if err != nil {
		return awayStartPlan{}, err
	}
	id, err := away.NewID()
	if err != nil {
		return awayStartPlan{}, err
	}
	level = away.StartLevel(cur, level, now)
	start := away.Start{Level: level, Extras: away.StartExtras(cur, level, extras, now), Scope: scopes, Projects: projects, Until: until, For: length, By: away.By{Kind: away.ByPerson, Device: awayDevice(), Check: check}, ID: id, Digest: digest, Loops: awayReadableLoops(loops)}
	trying := start
	if level == away.Extended {
		trying.By.Check = away.CheckPresence
	}
	trial, _, err := away.Begin(nil, trying, now)
	if err != nil {
		return awayStartPlan{}, err
	}
	result, _, err := away.Begin(cur, trying, now)
	if err != nil {
		return awayStartPlan{}, err
	}
	return awayStartPlan{start: start, channels: awayChannels(loops, trial), unused: awayUnusedReports(loops, trial), loops: loops, now: now, level: level, result: result}, nil
}

func awayPresenceText(action string, r away.Record, unnoticed string) string {
	text := "looptender: " + action + " at " + r.Level
	if len(r.Extras) > 0 {
		text += " with " + strings.Join(r.Extras, ", ")
	}
	text += " until " + awayEndText(r)
	if unnoticed != "" {
		text += ", " + unnoticed
	}
	text += ", for "
	for i, scope := range r.Scope {
		kind, name, _ := strings.Cut(scope, ":")
		item := fmt.Sprintf("%s “%s”", kind, name)
		if i > 0 {
			item = ", " + item
		}
		rest := fmt.Sprintf(" and %d more", len(r.Scope)-i)
		if len(text)+len(item)+len(rest) > presenceReasonMax {
			return text + rest
		}
		text += item
	}
	return text
}

var errAwayChangedMeanwhile = errors.New("the away state changed while the check was open, so what you confirmed is not what would start; nothing changed, run it again")

func awayConfirmedSame(confirmed, next away.Record) bool {
	return confirmed.Level == next.Level && slices.Equal(confirmed.Extras, next.Extras) && slices.Equal(confirmed.Scope, next.Scope) && confirmed.End().Equal(next.End())
}

func awayRunStart(ctx context.Context, plan awayStartPlan, dir string, presence presenceChecker) (awayStartResult, error) {
	start := plan.start
	notice := away.NoticeAccepted
	out := awayStartResult{noChannel: len(plan.channels) == 0}
	if out.noChannel {
		notice = away.NoticeNoChannel
	}
	if out.noChannel || plan.level == away.Extended {
		unnoticed := ""
		if out.noChannel {
			unnoticed = "with no channel to tell you"
		}
		if err := confirmPresenceFor(ctx, presence, awayDigest(start.ID), awayPresenceText("go away", plan.result, unnoticed), awayNow); err != nil {
			return out, &awayPresenceRefused{cause: err, level: plan.level, unused: plan.unused}
		}
		start.By.Check = away.CheckPresence
	}
	r, err := away.Update(dir, func(cur *away.Record, _ bool) (away.Change, error) {
		if plan.same != nil && !plan.same(cur) {
			return away.Change{}, errAwayChangedMeanwhile
		}
		next, ext, err := away.Begin(cur, start, plan.now)
		if err == nil && start.By.Check == away.CheckPresence && !awayConfirmedSame(plan.result, next) {
			return away.Change{}, errAwayChangedMeanwhile
		}
		out.extended = ext
		next.Notice = notice
		return away.Change{Next: &next}, err
	})
	if err != nil {
		return out, err
	}
	out.record = r
	out.results, out.accepted = awayNotify(ctx, plan.channels, awayNoticeFor(*r, out.extended, plan.loops, plan.now))
	if out.noChannel || out.accepted {
		return out, nil
	}
	confirmed := confirmPresenceFor(ctx, presence, awayDigest(r.ID+"-unseen"), awayPresenceText("stay away", *r, "with nobody told"), awayNow) == nil
	r, err = away.Update(dir, func(cur *away.Record, _ bool) (away.Change, error) {
		if cur == nil || cur.ID != out.record.ID || !cur.Active() {
			return away.Change{}, nil
		}
		next := *cur
		if confirmed {
			next.By.Check, next.ChangedAt, next.Generation = away.CheckPresence, awayNow().UTC(), cur.Generation+1
		} else {
			done, ok := away.Finish(*cur, away.EndUnseen, awayNow().UTC())
			if !ok {
				return away.Change{}, nil
			}
			next = done
		}
		next.Notice = away.NoticeNone
		return away.Change{Next: &next}, nil
	})
	if err != nil {
		return out, fmt.Errorf("the away state could not be updated after the notice failed: %w", err)
	}
	out.record = r
	out.unseen = !confirmed
	return out, nil
}

var errAwayNotAway = errors.New("there is no away state to end")

func awayEndNow(dir, endedBy string, now time.Time) (*away.Record, bool, error) {
	ended := false
	r, err := away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable {
			return away.Change{}, away.ErrUnreadable
		}
		if cur == nil || !cur.Active() {
			return away.Change{}, nil
		}
		why, at := endedBy, now
		if w, t, lapsed := cur.Lapse(now); lapsed {
			why, at = w, t
		}
		next, ok := away.Finish(*cur, why, at)
		if !ok {
			return away.Change{}, nil
		}
		ended = true
		return away.Change{Next: &next}, nil
	})
	if err == nil && r == nil {
		return nil, false, errAwayNotAway
	}
	if err != nil {
		return nil, false, err
	}
	if r.Active() {
		return nil, false, errors.New("the away state could not be ended")
	}
	return r, ended, nil
}
