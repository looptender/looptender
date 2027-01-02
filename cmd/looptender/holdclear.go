package main

import (
	"os"
	"strings"
	"sync"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/session"
)

func checkHoldClearer(cfg *config.Config, caller string) error {
	thread := ""
	if a := activeAgent(cfg); a.Adapter == "bb" && a.BB != nil {
		thread = a.BB.Thread
	}
	return control.CheckHoldClearer(control.HoldClearer{Caller: caller, TargetThread: thread, Supervised: supervisedBy(cfg.Loop.StateDir)})
}

func supervisedBy(stateDir string) bool {
	marked := os.Getenv(control.SupervisedLoopVar)
	if marked == "" {
		return false
	}
	self := session.CleanPath(stateDir)
	return self != "" && session.CleanPath(marked) == self
}

var selfMark struct {
	sync.Mutex
	depth int
	old   string
	had   bool
}

func markSupervised(stateDir string) func() {
	old, had := os.LookupEnv(control.SupervisedLoopVar)
	selfMark.Lock()
	if selfMark.depth == 0 {
		selfMark.old, selfMark.had = old, had
	}
	selfMark.depth++
	selfMark.Unlock()
	if p := session.CleanPath(stateDir); p != "" {
		os.Setenv(control.SupervisedLoopVar, p)
	}
	return func() {
		if had {
			os.Setenv(control.SupervisedLoopVar, old)
		} else {
			os.Unsetenv(control.SupervisedLoopVar)
		}
		selfMark.Lock()
		selfMark.depth--
		selfMark.Unlock()
	}
}

func environBeforeSelfMark(env []string) []string {
	selfMark.Lock()
	defer selfMark.Unlock()
	if selfMark.depth == 0 {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, control.SupervisedLoopVar+"=") {
			out = append(out, kv)
		}
	}
	if selfMark.had {
		out = append(out, control.SupervisedLoopVar+"="+selfMark.old)
	}
	return out
}

func adoptedSupervisor(stateDir string) func() {
	if supervisedBy(stateDir) {
		os.Unsetenv(control.SupervisedLoopVar)
	}
	left := enterCheckCaller()
	unmark := markSupervised(stateDir)
	return func() {
		unmark()
		left()
	}
}
