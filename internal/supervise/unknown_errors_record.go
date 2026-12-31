package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const appVersionTime = 5 * time.Second

func (t *tick) recordUnknownError(a adapter.Adapter, agent config.Agent, target string, obs decide.Observation) {
	if t.opts.DryRun || !decide.UnknownError(obs) || decide.StoppedByTurnCap(obs) || obs.Unfamiliar.Code == adapter.CodeNotRead {
		return
	}
	rec, err := state.LoadUnknownErrors(t.loop.StateDir)
	if err != nil {
		t.warn("the record of unknown errors could not be read, so this error is not counted: %v", err)
		return
	}
	turn := obs.ErrorTurn
	if turn == "" {
		turn = settledTurnID(a)
	}
	if turn != "" {
		turn = errorTurnKey(target + "\x00" + turn)
	}
	last := t.st.LastState
	if rec.Counted(turn, t.st.LastSendAttemptAt, last != string(decide.Error) && last != string(decide.Unknown)) {
		return
	}
	kind := unknownErrorKind(agent, obs)
	rec.Record(kind, "", turn, t.now)
	if err := state.SaveUnknownErrors(t.loop.StateDir, rec); err != nil {
		t.warn("an unknown error could not be recorded: %v", err)
		return
	}
	if !rec.SetVersion(kind, t.appVersion(agent)) {
		return
	}
	if err := state.SaveUnknownErrors(t.loop.StateDir, rec); err != nil {
		t.warn("the app's version could not be recorded with an unknown error: %v", err)
	}
}

func unknownErrorKind(agent config.Agent, obs decide.Observation) state.UnknownErrorKind {
	said := errorSaid(obs)
	k := state.UnknownErrorKind{App: agent.Adapter, Provider: routeProvider(agent), Type: said.Category, Code: said.Code, ExitCode: obs.Evidence.ExitCode}
	if obs.Evidence.HTTPStatus != nil {
		k.HTTPStatus = *obs.Evidence.HTTPStatus
	}
	return k
}

func (t *tick) appVersion(agent config.Agent) string {
	if t.opts.AppVersion == nil || t.left() < 2*appVersionTime {
		return ""
	}
	ctx, cancel := context.WithTimeout(t.ctx, appVersionTime)
	defer cancel()
	return t.opts.AppVersion(ctx, agent)
}
