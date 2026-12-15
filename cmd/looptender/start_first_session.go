package main

import (
	"fmt"
	"path/filepath"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

var startFirstSessionByPerson = reviewLevelByPerson

func startOpensFirstSession(cfg *config.Config) bool {
	adapter := cfg.Loop.Agent.Adapter
	if adapter == config.CustomAdapter || !runner.KeepsSessionFile(adapter) {
		return false
	}
	return runner.Dir(filepath.Join(cfg.Loop.StateDir, "targets", state.Primary)).Session() == ""
}

func startFirstSessionProblem(cfg *config.Config, path string) string {
	if !startOpensFirstSession(cfg) || startFirstSessionByPerson() {
		return ""
	}
	return fmt.Sprintf("start refused, nothing changed: this would start the first %s session of loop %s, which only a person may do. Run `looptender start -c %s` from an ordinary terminal outside BB, with no supervised-loop marker.", cfg.Loop.Agent.Adapter, cfg.Loop.Name, shellQuote(path))
}
