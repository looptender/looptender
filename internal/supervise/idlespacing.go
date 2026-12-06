package supervise

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// idleFacts is a digest of the structured facts the idle spacing rule
// watches: the Git progress fingerprint (as the time it last changed), the
// latest child outcome notice and the turn counts (both leaving out a notice
// in which every lane completed, once it has had its own turn), the goal
// revision, which direct lanes BB lists in error, the
// control record (any control change, including resume), and the target with
// what last set it, the last handoff or switch-back and the last timing step
// or retarget. It returns the digest as the facts are now, and as they will
// be once an idle wake sent now has been requested and has started its one
// turn. A session error is handled apart: it clears the record. Nothing here
// reads transcript or message text, and the digest holds no identifier.
func (t *tick) idleFacts(obs decide.Observation, ctl control.File) (now, afterWake string) {
	now, afterWake, _ = t.idleFactsVerified(obs, ctl)
	return now, afterWake
}

// idleFactsVerified is idleFacts, and whether every fact is there and could
// be read: the Git progress fingerprint, which a loop with no
// progress.repositories does not have, the goal record, and the session's
// turn counts, which only some adapters have. A digest with a fact missing
// still compares equal to itself, which is enough to space a wake and not
// enough to hold a loop: without repositories a session that commits on
// every wake would look unchanged.
//
// With idle_spacing.hold_after set, its value is part of the digest, so the
// count behind a hold starts when the key is set or changed and never
// includes wakes from before. A loop without the key has the digest it had.
func (t *tick) idleFactsVerified(obs decide.Observation, ctl control.File) (now, afterWake string, verified bool) {
	ts := func(v time.Time) string { return strconv.FormatInt(v.UnixNano(), 10) }
	goal := "none"
	if g, err := control.LoadGoal(t.loop.StateDir); err != nil {
		goal = "unavailable"
	} else if g != nil {
		s := g.Summary()
		goal = s.ID + "/" + strconv.FormatUint(s.Revision, 10)
	}
	progress := "untracked"
	if len(t.loop.Progress.Repositories) > 0 {
		progress = ts(t.st.ProgressChangedAt)
	}
	var step, retarget time.Time
	if tm := t.st.Timing; tm != nil {
		if tm.LastMove != nil {
			step = tm.LastMove.At
		}
		if tm.Retarget != nil {
			retarget = tm.Retarget.At
		}
	}
	parts := []string{
		"progress=" + progress,
		"child_outcome=" + strconv.FormatInt(obs.ChildOutcome, 10),
		// The adapter sorts the list. A lane entering error or leaving it is
		// a change; the same lanes still in error are not.
		"errored_lanes=" + strings.Join(obs.ErroredChildren, ","),
		"goal=" + goal,
		"control=" + ts(ctl.UpdatedAt),
		"target=" + t.st.Target() + "/" + t.st.TargetSetBy,
		"handoff=" + ts(t.st.LastHandoffAt),
		"timing=" + ts(step) + "/" + ts(retarget),
	}
	if n := t.loop.Progress.IdleSpacingHoldAfter(); n > 0 {
		parts = append(parts, "hold_after="+strconv.Itoa(n))
	}
	digest := func(turns string) string {
		sum := sha256.Sum256([]byte(strings.Join(append(parts, "turns="+turns), "\n")))
		return hex.EncodeToString(sum[:12])
	}
	// A wake adds one request and, once it runs, one turn start. Matching
	// the record therefore means exactly that happened since the wake: its
	// turn started, nobody else asked for a turn, and, since the rule acts
	// only on an idle session, the turn has ended. Until then, and after
	// anyone else's message, the facts differ.
	//
	// The one request that is not a change is a provider's typed notice that
	// lanes completed, once it has had its own turn: the session has already
	// been told, by that turn, and waking it again only repeats the news.
	// Each such notice is taken off both counts, and the adapter counts one
	// only when it started a turn of its own; one queued into another turn
	// or followed by a retried request, a lane that failed or was
	// interrupted, and any message still differ.
	c := obs.Turns
	if c == nil {
		return digest("unknown"), digest("unknown"), false
	}
	r, s := c.Requests-c.CompletedNotices, c.Starts-c.CompletedNotices
	count := func(r, s int64) string { return strconv.FormatInt(r, 10) + "/" + strconv.FormatInt(s, 10) }
	return digest(count(r, s)), digest(count(r+1, s+1)), goal != "unavailable" && len(t.loop.Progress.Repositories) > 0
}

// idleSpacingInput returns the rule's input for this check. With the key off
// it forgets the record and returns the zero input, which never spaces. A
// session seen in error ends the run of unchanged wakes: the error and the
// recovery that follows are changes.
//
// A direct lane in error, from the child listing's status, is a watched fact:
// a lane entering error or leaving it starts the spacing over, and the wake
// that tells the session about a new one carries a child-error notice, which
// is never spaced. The same lanes still in error once the session has been
// woken with them are not news, so they no longer keep every idle wake
// unspaced. hold_after never holds while a lane is in error: the spacing
// delays a wake, a hold would stop them.
func (t *tick) idleSpacingInput(obs decide.Observation, ctl control.File) decide.IdleSpacing {
	first, max := t.loop.Progress.IdleSpacingWaits()
	t.idleFactsAfterWake, t.idleRepeat = "", nil
	if max <= 0 || obs.State == decide.Error {
		t.st.IdleSpacing = nil
		if max <= 0 {
			t.idleRepeatInput(obs, ctl)
		}
		return decide.IdleSpacing{}
	}
	var now string
	var verified bool
	now, t.idleFactsAfterWake, verified = t.idleFactsVerified(obs, ctl)
	// Equal digests mean the facts read the same way at the last idle wake,
	// so a comparison verified now was verified then.
	in := decide.IdleSpacing{First: first, Max: max, HoldAfter: t.loop.Progress.IdleSpacingHoldAfter(), Verified: verified}
	if len(obs.ErroredChildren) > 0 {
		in.HoldAfter = 0
	}
	if r := t.st.IdleSpacing; r != nil && !r.LastWakeAt.IsZero() && r.Facts == now {
		in.Unchanged = r.Unchanged + 1
		in.SinceIdleWake = t.now.Sub(r.LastWakeAt)
	}
	return in
}

// idleRepeatInput is the same comparison for a loop with the key off, kept
// in its own record (state.IdleRepeatFileName) for status only: whether the
// idle wake on record changed none of the facts the rule watches. It returns
// nothing and feeds no decision. As under the rule, a session in error ends
// the run of unchanged wakes, and a direct lane entering or leaving error is
// a change. A record that cannot be read is left alone and nothing is
// counted at this check.
func (t *tick) idleRepeatInput(obs decide.Observation, ctl control.File) {
	if t.opts.DryRun {
		return
	}
	rec, err := state.LoadIdleRepeat(t.loop.StateDir)
	if err != nil {
		return
	}
	if obs.State == decide.Error {
		if rec.Last != nil {
			rec.Last = nil
			t.saveIdleRepeat(rec)
		}
		return
	}
	t.idleRepeat = rec
	var now string
	now, t.idleRepeatAfterWake = t.idleFacts(obs, ctl)
	t.idleRepeatUnchanged = rec.Last != nil && rec.Last.Facts == now
}

func (t *tick) saveIdleRepeat(rec *state.IdleRepeatRecord) {
	if err := state.SaveIdleRepeat(t.loop.StateDir, rec); err != nil {
		t.warn("the record of idle wakes could not be saved: %v", err)
	}
}

// recordIdleRepeat is recordIdleWake for a loop with the key off: it counts
// the wake, whether it followed an idle wake that changed nothing, and
// whether idle spacing at its defaults would have made it wait, replayed by
// decide.ReplayIdleSpacing. A wake that carried a child-error notice counts
// as a change. Nothing here is read by a decision.
func (t *tick) recordIdleRepeat(childNotice bool) {
	rec := t.idleRepeat
	if rec == nil {
		return
	}
	var replay decide.IdleReplay
	if r := rec.Last; r != nil {
		replay = decide.IdleReplay{LastWakeAt: r.ReplayWakeAt, Unchanged: r.ReplayUnchanged}
	}
	unchanged := t.idleRepeatUnchanged && !childNotice
	replay, wouldWait := decide.ReplayIdleSpacing(replay, config.DefaultIdleSpacingFirst, config.DefaultIdleSpacingMax, unchanged, t.now)
	rec.Count(unchanged, wouldWait, t.now)
	rec.Last = &state.IdleRepeat{Facts: t.idleRepeatAfterWake, ReplayWakeAt: replay.LastWakeAt, ReplayUnchanged: replay.Unchanged}
	t.saveIdleRepeat(rec)
}

// recordIdleWake runs once the adapter accepted an ordinary idle wake. A
// failed send records nothing: it started no turn, so it is not a wake that
// changed nothing. A wake that carried a child-error notice starts the count
// over: the notice is a change.
func (t *tick) recordIdleWake(in decide.Input, childNotice bool) {
	t.recordIdleRepeat(childNotice)
	if t.idleFactsAfterWake == "" {
		return
	}
	n := in.IdleSpacing.Unchanged
	if childNotice {
		n = 0
	}
	t.st.IdleSpacing = &state.IdleSpacing{LastWakeAt: t.now, Facts: t.idleFactsAfterWake, Unchanged: n}
}

// noteIdleSpacing records the final decision of a check: when a spaced idle
// wake is due and why, for status, and the count of spaced wakes per day.
// Neither is ever read by a decision.
func (t *tick) noteIdleSpacing(in decide.Input, d decide.Decision) {
	r := t.st.IdleSpacing
	if r == nil || t.opts.DryRun {
		return
	}
	if d.IdleWait == "" {
		r.WaitUntil, r.Wait = time.Time{}, ""
		return
	}
	s := in.IdleSpacing
	r.WaitUntil = r.LastWakeAt.Add(decide.IdleSpacingWait(s.First, s.Max, s.Unchanged))
	r.Wait = string(d.IdleWait)
	t.st.CountIdleSpaced(string(d.IdleWait), t.now)
}
