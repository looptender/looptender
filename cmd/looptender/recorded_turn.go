package main

import (
	"context"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func recordedTurn(cfg *config.Config) (runner.LoopTurn, bool) {
	r := loadConfigRecord(cfg.Path())
	if r == nil || r.unreadable {
		return runner.LoopTurn{}, false
	}
	_, stateDir, _ := r.state(cfg.Path(), cfg)
	if !samePath(stateDir, cfg.Loop.StateDir) {
		return runner.LoopTurn{}, false
	}
	st, err := state.Load(stateDir)
	if err != nil {
		return runner.LoopTurn{}, false
	}
	return runner.RunningLoopTurn(stateDir, st.Target())
}

func recordedTurnRuns(cfg *config.Config) bool {
	_, ok := recordedTurn(cfg)
	return ok
}

func endRecordedTurn(ctx context.Context, cfg *config.Config) (asked, ended bool) {
	turn, ok := recordedTurn(cfg)
	if !ok {
		return false, false
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || !ctl.Stop {
		return false, false
	}
	return turn.End(ctx)
}
