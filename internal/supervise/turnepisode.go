package supervise

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// saveTurnEpisode saves state.TurnEpisodeFileName; tests replace it to fail.
var saveTurnEpisode = state.SaveTurnEpisode

// NewEpisodeTurnWorked is the check result's NewEpisode when the session
// worked and failed again between two checks.
const NewEpisodeTurnWorked = "turn_worked"

// turnWorked starts a new error episode when an errored check shows that the
// session itself worked since the previous errored check and then failed
// again: the adapter names a turn ended by an error that is not the one the
// previous errored check saw, so it started after that check (and so after
// any re-prompt that check sent), and says the turn produced agent output
// before it failed. Git progress cannot show this (see the episode rule in
// check); only the adapter's evidence about the session's own turns can.
//
// Anything ambiguous keeps the current episode: an unnamed turn on either
// check, the same turn, a turn whose output is not known, another target, a
// declined turn, which has its own rules, or a record
// (state.TurnEpisodeFileName) that cannot be read or saved. A record that
// cannot be read is replaced by one that counts the episode as already
// started over, so it cannot refund the one-restart bound. The backoff
// after the latest re-prompt is kept (decide.Input.BackoffKept), and at most
// one such restart is made until the episode ends on recovery evidence
// (idle, or active with Git progress). Merely active does not count, because
// a re-prompt makes the session active, so a session that keeps answering a
// little and failing still reaches the re-prompt cap and its hold. Nudges
// are per turn and are already zero on an errored check. Loop-wide limits
// are never touched.
//
// The record is saved before any count changes, so a restart whose mark
// could not be saved is not made. A dry run reads it and saves nothing.
func (t *tick) turnWorked(obs decide.Observation) {
	rec, err := state.LoadTurnEpisode(t.loop.StateDir)
	if err != nil {
		// Whether this episode was already started over is not known, so
		// the replacement says it was: no restart until the episode ends on
		// recovery evidence (endTurnEpisode). Its count of restarts is lost.
		t.warn("the record of worked turns could not be read: %v", err)
		rec = state.TurnEpisode{Version: state.TurnEpisodeVersion, Restarted: true}
	}
	prev, prevTarget := rec.ErrorTurnSeen, rec.ErrorTurnTarget
	turn := errorTurnKey(obs.ErrorTurn)
	next := rec
	next.ErrorTurnSeen, next.ErrorTurnTarget = turn, t.res.Target
	if turn == "" {
		next.ErrorTurnTarget = ""
	}
	restart := true
	switch {
	case turn == "" || prev == "" || turn == prev || prevTarget != t.res.Target:
		restart = false
	case !obs.ErrorTurnOutput || decide.Declined(obs.ErrorClass) || rec.Restarted:
		restart = false
	case t.st.Reprompts == 0 && t.st.HandoffDeferrals == 0 && len(t.st.HandoffBriefs) == 0:
		restart = false // nothing has been spent in this episode
	}
	if restart {
		next.Restarted, next.Episodes, next.LastAt = true, rec.Episodes+1, t.now.UTC()
	}
	if next != rec && !t.opts.DryRun {
		if err := saveTurnEpisode(t.loop.StateDir, next); err != nil {
			t.warn("the record of worked turns could not be saved: %v", err)
			return
		}
	}
	if !restart {
		return
	}
	t.st.Reprompts = 0 // LastRepromptAt stays: the backoff still applies
	t.st.HandoffBriefs = nil
	t.st.ClearDeferrals()
	t.res.NewEpisode = NewEpisodeTurnWorked
}

// endTurnEpisode forgets the turn seen and the one-restart mark when the
// episode ends on recovery evidence. The count stays, for status.
func (t *tick) endTurnEpisode() {
	if t.opts.DryRun {
		return
	}
	rec, err := state.LoadTurnEpisode(t.loop.StateDir)
	switch {
	case err != nil:
		// Recovery ends the episode whatever the record said, so an
		// unreadable one is replaced here; its count of restarts is lost.
		rec = state.TurnEpisode{Version: state.TurnEpisodeVersion}
	case rec.ErrorTurnSeen == "" && rec.ErrorTurnTarget == "" && !rec.Restarted:
		return
	}
	rec.ErrorTurnSeen, rec.ErrorTurnTarget, rec.Restarted = "", "", false
	if err := saveTurnEpisode(t.loop.StateDir, rec); err != nil {
		t.warn("the record of worked turns could not be saved: %v", err)
	}
}

// errorTurnKey is how the record keeps a turn name: a short hash, so no
// thread or turn identifier is stored for it.
func errorTurnKey(name string) string {
	if name == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("error-turn\x00" + name))
	return hex.EncodeToString(sum[:8])
}
