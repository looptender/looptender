package supervise

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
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

func signInHoldKey(turn string, at time.Time) string {
	if turn == "" {
		return ""
	}
	return "sign-in\x00" + turn + "\x00" + at.UTC().Format(time.RFC3339Nano)
}

func (t *tick) signInAcknowledged(obs decide.Observation) bool {
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrAuth || obs.SignInTo == "" || obs.ErrorTurn == "" {
		return false
	}
	ep, err := state.LoadTurnEpisode(t.loop.StateDir)
	if err != nil || ep.ErrorTurnTarget != t.res.Target || ep.ErrorTurnSeen == "" {
		return false
	}
	j, err := incident.Load(t.loop.StateDir)
	if err != nil {
		return false
	}
	resumed := j.LastPersonResume()
	if !resumed.After(t.st.LastSendAttemptAt) || resumed.After(t.now) {
		return false
	}
	released := false
	for i := len(j.Records) - 1; i >= 0; i-- {
		r := j.Records[i]
		if r.DryRun {
			continue
		}
		if r.Kind == "control" && r.ControlBefore != nil && r.ControlAfter != nil && r.ControlBefore.AwaitingUser != r.ControlAfter.AwaitingUser {
			if released || r.ControlAfter.AwaitingUser || r.ControlChange == nil || !r.ControlChange.SaveObservedAt.Equal(resumed) {
				return false
			}
			released = true
		}
		if r.Kind == "tick" && r.Action == "await_user" {
			return released && r.TargetKey == incident.TargetKey(t.res.Target) && r.Outcome == "succeeded" &&
				r.ControlAfter != nil && r.ControlAfter.AwaitingUser && resumed.After(r.CheckStartedAt) &&
				ep.ErrorTurnSeen == errorTurnKey(signInHoldKey(obs.ErrorTurn, r.CheckStartedAt))
		}
	}
	return false
}
