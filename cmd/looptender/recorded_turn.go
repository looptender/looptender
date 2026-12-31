package main

import (
	"context"
	"path/filepath"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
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
	if !stopIsSaved(cfg) {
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

func endNotedTurn(ctx context.Context, folder string) (asked, ended bool) {
	if ctx.Err() != nil {
		return false, false
	}
	st, err := state.Load(folder)
	if err != nil {
		return false, false
	}
	turn, ok := runner.RunningLoopTurn(folder, st.Target())
	if !ok || turn.Ask() != nil {
		return false, false
	}
	return true, runner.LoopTurnsEnded(ctx, []runner.LoopTurn{turn})[0]
}

func endStoppedTurn(ctx context.Context, cfg *config.Config) (asked, ended bool) {
	if loadConfigRecord(cfg.Path()) != nil {
		return endRecordedTurn(ctx, cfg)
	}
	folder, err := holdFolder(cfg)
	if err != nil || !stopIsSaved(cfg) {
		return false, false
	}
	return endNotedTurn(ctx, folder)
}
