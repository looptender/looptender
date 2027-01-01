package supervise

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

var saveTurnEpisode = state.SaveTurnEpisode

const NewEpisodeTurnWorked = "turn_worked"

func (t *tick) turnWorked(obs decide.Observation) {
	rec, err := state.LoadTurnEpisode(t.loop.StateDir)
	if err != nil {
		t.warn("the record of worked turns could not be read: %v", err)
		rec = state.TurnEpisode{Version: state.TurnEpisodeVersion, Restarted: true}
	}
	prev, prevTarget := rec.ErrorTurnSeen, rec.ErrorTurnTarget
	turn := errorTurnKey(obs.ErrorTurn)
	if t.observedOnly() && (turn == "" || prev != turn || prevTarget != t.res.Target) {
		t.st.DeclineHeldTarget = ""
	}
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
		restart = false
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
	t.st.Reprompts, t.st.StepWait = 0, nil
	t.st.HandoffBriefs = nil
	t.st.ClearDeferrals()
	t.res.NewEpisode = NewEpisodeTurnWorked
}

func (t *tick) endTurnEpisode() {
	if t.opts.DryRun {
		return
	}
	rec, err := state.LoadTurnEpisode(t.loop.StateDir)
	switch {
	case err != nil:
		rec = state.TurnEpisode{Version: state.TurnEpisodeVersion}
	case rec.ErrorTurnSeen == "" && rec.ErrorTurnTarget == "" && !rec.Restarted:
		return
	}
	rec.ErrorTurnSeen, rec.ErrorTurnTarget, rec.Restarted = "", "", false
	if err := saveTurnEpisode(t.loop.StateDir, rec); err != nil {
		t.warn("the record of worked turns could not be saved: %v", err)
	}
}

func errorTurnKey(name string) string {
	if name == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("error-turn\x00" + name))
	return hex.EncodeToString(sum[:8])
}
