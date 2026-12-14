package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/away"
)

type awayStartPlan struct {
	start    away.Start
	channels []awayChannel
	loops    []awayLoopRef
	now      time.Time
	level    string
}

type awayStartResult struct {
	record    *away.Record
	extended  bool
	results   []awayNoticed
	accepted  bool
	noChannel bool
	unseen    bool
}

type awayPresenceRefused struct{ cause error }

func (e *awayPresenceRefused) Error() string {
	return fmt.Sprintf("no BB push channel is set up for the loops in scope, so the start notice would reach nobody, and the Touch ID or password check did not confirm it (%v); nothing changed", cloudPresenceError(e.cause))
}

func awayPlanStart(cur *away.Record, level, digest string, scopes []string, known []away.Project, loops []awayLoopRef, until time.Time, length time.Duration, now time.Time) (awayStartPlan, error) {
	projects, err := awayCheckScopes(scopes, loops, known)
	if err != nil {
		return awayStartPlan{}, err
	}
	id, err := away.NewID()
	if err != nil {
		return awayStartPlan{}, err
	}
	start := away.Start{Level: level, Scope: scopes, Projects: projects, Until: until, For: length, By: away.By{Kind: away.ByPerson, Device: awayDevice(), Check: away.CheckSession}, ID: id, Digest: digest}
	trial, _, err := away.Begin(nil, start, now)
	if err != nil {
		return awayStartPlan{}, err
	}
	return awayStartPlan{start: start, channels: awayChannels(loops, trial), loops: loops, now: now, level: away.StartLevel(cur, level, now)}, nil
}

func awayRunStart(ctx context.Context, plan awayStartPlan, dir string, presence presenceChecker) (awayStartResult, error) {
	start := plan.start
	notice := away.NoticeAccepted
	out := awayStartResult{noChannel: len(plan.channels) == 0}
	if out.noChannel {
		if err := confirmPresenceFor(ctx, presence, awayDigest(start.ID), "looptender: go away at "+plan.level+" with no channel to tell you", awayNow); err != nil {
			return out, &awayPresenceRefused{cause: err}
		}
		start.By.Check = away.CheckPresence
		notice = away.NoticeNoChannel
	}
	r, err := away.Update(dir, func(cur *away.Record, _ bool) (away.Change, error) {
		next, ext, err := away.Begin(cur, start, plan.now)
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
	confirmed := confirmPresenceFor(ctx, presence, awayDigest(r.ID+"-unseen"), "looptender: stay away at "+r.Level+" with nobody told", awayNow) == nil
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
