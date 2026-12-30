package main

import (
	"context"
	"path/filepath"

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
	turn, ok := runner.RunningLoopTurn(stateDir, st.Target())
	if ok && r.StateFolder != "" && filepath.Clean(stateDir) == filepath.Clean(r.StateDir) && turn.StateDir != r.StateFolder {
		return runner.LoopTurn{}, false
	}
	return turn, ok
}

func recordedTurnRuns(cfg *config.Config) bool {
	_, ok := recordedTurn(cfg)
	return ok
}

func askRecordedTurn(cfg *config.Config) (runner.LoopTurn, bool) {
	turn, ok := recordedTurn(cfg)
	if !ok {
		return runner.LoopTurn{}, false
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || !ctl.Stop {
		return runner.LoopTurn{}, false
	}
	return turn, turn.Ask() == nil
}

func endRecordedTurn(ctx context.Context, cfg *config.Config) (asked, ended bool) {
	if ctx.Err() != nil {
		return false, false
	}
	turn, ok := askRecordedTurn(cfg)
	return ok, ok && runner.LoopTurnsEnded(ctx, []runner.LoopTurn{turn})[0]
}
