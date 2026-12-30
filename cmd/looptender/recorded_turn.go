package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func recordedTurnDir(cfg *config.Config) (runner.Dir, bool) {
	r := loadConfigRecord(cfg.Path())
	if r == nil || r.unreadable {
		return "", false
	}
	_, stateDir, _ := r.state(cfg.Path(), cfg)
	if !samePath(stateDir, cfg.Loop.StateDir) {
		return "", false
	}
	st, err := state.Load(stateDir)
	if err != nil {
		return "", false
	}
	target := st.Target()
	if target == "." || target == ".." || strings.ContainsAny(target, `/\:`) {
		return "", false
	}
	targets := filepath.Join(stateDir, "targets")
	dir := filepath.Join(targets, target)
	for _, path := range []string{targets, dir} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return "", false
		}
	}
	return runner.Dir(dir), true
}

func recordedTurnRuns(cfg *config.Config) bool {
	dir, ok := recordedTurnDir(cfg)
	return ok && dir.OwnTurnRuns()
}

func endRecordedTurn(cfg *config.Config) bool {
	dir, ok := recordedTurnDir(cfg)
	if !ok {
		return false
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || !ctl.Stop {
		return false
	}
	ended, err := dir.StopOwnTurn()
	return ended && err == nil
}
