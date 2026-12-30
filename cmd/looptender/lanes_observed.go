package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
)

const (
	claudeCodeSessionVar = "CLAUDE_CODE_SESSION_ID"
	claudeCodeHarness    = "claude-code"
)

type observedCaller int

const (
	observedCallerNotObserved observedCaller = iota
	observedCallerPerson
	observedCallerOwnSession
	observedCallerOtherSession
)

func observedSessionRef(cfg *config.Config) (harness, id string, ok bool) {
	if !config.ObservedOnly(cfg.Loop.Adapter) || cfg.Loop.Sessionpipe == nil {
		return "", "", false
	}
	return config.SplitSessionpipeRef(cfg.Loop.Sessionpipe.Session)
}

func observedCallerOf(observed bool, harness, session, sessionVar string) observedCaller {
	switch {
	case !observed:
		return observedCallerNotObserved
	case sessionVar == "":
		return observedCallerPerson
	case harness == claudeCodeHarness && session != "" && session == sessionVar:
		return observedCallerOwnSession
	}
	return observedCallerOtherSession
}

func observedLaneCaller(cfg *config.Config) observedCaller {
	harness, id, ok := observedSessionRef(cfg)
	return observedCallerOf(ok || config.ObservedOnly(cfg.Loop.Adapter), harness, id, os.Getenv(claudeCodeSessionVar))
}

var errObservedOtherSession = errors.New("a Claude Code session can spawn lanes only for the observed loop it is the session of")

func observedLaneStart(caller observedCaller, gate decide.Control, summary string, loadErr error) error {
	switch caller {
	case observedCallerOtherSession:
		return errObservedOtherSession
	case observedCallerOwnSession:
		if loadErr != nil {
			return fmt.Errorf("the loop's control record cannot be read: %w", loadErr)
		}
		if !decide.ControlAdmitsLanes(gate) {
			return fmt.Errorf("the loop's control state is %q, and the loop's own session cannot start lanes in that state", summary)
		}
	}
	return nil
}

func observedLaneControl(cfg *config.Config) error {
	caller := observedLaneCaller(cfg)
	if caller != observedCallerOwnSession {
		return observedLaneStart(caller, decide.Control{}, "", nil)
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	return observedLaneStart(caller, ctl.Gate(), ctl.Summary(), err)
}

func observedLaneProvider(cfg *config.Config) (provider string, err error) {
	harness, _, ok := observedSessionRef(cfg)
	if !ok || harness != claudeCodeHarness {
		return "", errors.New("lanes for an observed session are supported for a Claude Code session only in this build (sessionpipe.session claude-code:<id>)")
	}
	if len(cfg.Loop.LaneRoutes) == 0 {
		return "", errors.New("an observed loop has no route a lane can run on; add headless Claude Code or Codex routes under loop.lane_routes, then enable lanes")
	}
	seen := map[string]bool{}
	for _, r := range cfg.Loop.LaneRoutes {
		provider = nativelane.RouteProvider(r.Agent)
		seen[provider] = true
	}
	if len(seen) > 1 {
		return "", nil
	}
	return provider, nil
}
