package main

import (
	"fmt"
	"runtime"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

var startFirstSessionByPerson = startFirstSessionPersonCheck

func startFirstSessionPersonCheck() bool {
	if !startReadsProcessAncestry(runtime.GOOS) {
		return enrollByPerson()
	}
	return reviewLevelByPerson()
}

func startReadsProcessAncestry(goos string) bool { return goos == "darwin" || goos == "linux" }

func startSessionKind(cfg *config.Config) (covered, acp bool) {
	a := cfg.Loop.Agent
	switch a.Adapter {
	case "antigravity", "acp":
		return true, true
	case "cursor":
		return true, a.Cursor.ACP()
	case config.CustomAdapter:
		return a.Custom != nil && a.Custom.Definition.Capabilities.ExactResume, false
	}
	return runner.KeepsSessionFile(a.Adapter), false
}

func startOpensFirstSession(cfg *config.Config) (bool, error) {
	covered, acp := startSessionKind(cfg)
	if !covered {
		return false, nil
	}
	recorded, err := runner.SessionRecorded(cfg.Loop.StateDir, []string{"targets", state.Primary}, acp, runner.SessionValidator(cfg.Loop.Agent))
	return !recorded, err
}

func startFirstSessionProblem(cfg *config.Config, path string) string {
	first, err := startOpensFirstSession(cfg)
	if (!first && err == nil) || startFirstSessionByPerson() {
		return ""
	}
	if err != nil {
		return fmt.Sprintf("start refused, nothing changed: loop %s's saved %s session record cannot be read safely, so this may be its first session, which only a person may start. A person can check it and run `looptender start -c %s` from an ordinary terminal outside BB, with no supervised-loop marker. This check is cooperative.", cfg.Loop.Name, cfg.Loop.Agent.Adapter, shellQuote(path))
	}
	return fmt.Sprintf("start refused, nothing changed: this would start the first %s session of loop %s, which only a person may do. Run `looptender start -c %s` from an ordinary terminal outside BB, with no supervised-loop marker. This check is cooperative.", cfg.Loop.Agent.Adapter, cfg.Loop.Name, shellQuote(path))
}
