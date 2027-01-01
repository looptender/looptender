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

func (t *tick) idleFacts(obs decide.Observation, ctl control.File) (now, afterWake string) {
	now, afterWake, _ = t.idleFactsVerified(obs, ctl)
	return now, afterWake
}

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
	var last string
	recorded := false
	if obs.Turns == nil && t.idleTurns != nil {
		last, recorded = t.idleTurns.LastTurn()
	}
	turns := decide.IdleTurnFact(obs.Turns, last, recorded)
	t.idleFactParts, t.idleReadAfterWake = parts, turns.ReadAfterWake
	t.idleNow, t.idleAfterWake = idleDigest(parts, turns.Now), idleDigest(parts, turns.AfterWake)
	return t.idleNow, t.idleAfterWake, turns.Known && goal != "unavailable" && len(t.loop.Progress.Repositories) > 0
}

func idleDigest(parts []string, turns string) string {
	sum := sha256.Sum256([]byte(strings.Join(append(append([]string(nil), parts...), "turns="+turns), "\n")))
	return hex.EncodeToString(sum[:12])
}

func (t *tick) idleFactsAfterStartedTurn() {
	if !t.idleReadAfterWake {
		return
	}
	var id string
	read := false
	if t.idleTurns != nil {
		id, read = t.idleTurns.LastTurn()
	}
	after := idleDigest(t.idleFactParts, decide.IdleTurnAfterWake(id, read))
	t.idleAfterWake = after
	if t.idleFactsAfterWake != "" {
		t.idleFactsAfterWake = after
	}
	if t.idleRepeat != nil {
		t.idleRepeatAfterWake = after
	}
}

func (t *tick) idleSpacingInput(obs decide.Observation, ctl control.File) decide.IdleSpacing {
	first, max := t.loop.Progress.IdleSpacingWaits()
	t.idleFactsAfterWake, t.idleRepeat = "", nil
	t.idleNow, t.idleAfterWake = "", ""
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

func (t *tick) idleRepeatInput(obs decide.Observation, ctl control.File) {
	if t.opts.DryRun {
		return
	}
	rec, err := state.LoadIdleRepeat(t.loop.StateDir)
	if obs.State == decide.Error {
		if err == nil && rec.Last != nil {
			rec.Last = nil
			t.saveIdleRepeat(rec)
		}
		return
	}
	now, after := t.idleFacts(obs, ctl)
	if err != nil {
		return
	}
	t.idleRepeat, t.idleRepeatAfterWake = rec, after
	t.idleRepeatUnchanged = rec.Last != nil && rec.Last.Facts == now
}

func (t *tick) saveIdleRepeat(rec *state.IdleRepeatRecord) {
	if err := state.SaveIdleRepeat(t.loop.StateDir, rec); err != nil {
		t.warn("the record of idle wakes could not be saved: %v", err)
	}
}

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

func (t *tick) recordEarlyChecks(childNotice bool) {
	if t.opts.DryRun || t.idleNow == "" {
		return
	}
	last, err := state.LoadEarlyChecks(t.loop.StateDir)
	if err != nil {
		last = state.EarlyChecks{}
	}
	wake := state.IdleWake{Before: t.idleNow, After: t.idleAfterWake, Notice: childNotice, LastTurnEnded: t.turnEndedAt, At: t.now}
	if err := state.SaveEarlyChecks(t.loop.StateDir, last.AfterWake(wake)); err != nil {
		t.warn("the count that bounds early checks could not be saved: %v", err)
	}
}

func (t *tick) recordIdleWake(in decide.Input, childNotice bool) {
	t.idleFactsAfterStartedTurn()
	t.recordIdleRepeat(childNotice)
	t.recordEarlyChecks(childNotice)
	if t.idleFactsAfterWake == "" {
		return
	}
	n := in.IdleSpacing.Unchanged
	if childNotice {
		n = 0
	}
	t.st.IdleSpacing = &state.IdleSpacing{LastWakeAt: t.now, Facts: t.idleFactsAfterWake, Unchanged: n}
}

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
