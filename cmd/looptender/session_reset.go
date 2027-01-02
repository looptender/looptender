package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

const (
	sessionResetByThread   = "session_reset_by_thread"
	sessionResetByTerminal = "session_reset_by_terminal"
)

type sessionResetReport struct {
	SchemaVersion int      `json:"schemaVersion"`
	Type          string   `json:"type"`
	Loop          string   `json:"loop"`
	Target        string   `json:"target"`
	HadSession    bool     `json:"hadSession"`
	By            string   `json:"by"`
	Holds         []string `json:"holds"`
	Message       string   `json:"message"`
}

func sessionReset(e env, cfg *config.Config, target, note string, asJSON bool) int {
	caller := os.Getenv("BB_THREAD_ID")
	if err := checkHoldClearer(cfg, caller); err != nil {
		e.errf("session reset is a person's step: it is refused from the loop's own supervised session and from the BB thread the loop is supervising; run it from an ordinary terminal or another thread")
		return exitUsage
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("a check is running; try again in a moment")
		return exitSkipped
	}
	if err != nil {
		e.errf("lock: %v", err)
		return exitFailed
	}
	defer l.Release()
	if err := checkOwnership(cfg.Loop.StateDir, nil); err != nil {
		return ownershipError(e, err)
	}
	if err := checkTransferSources(cfg, false); err != nil {
		e.errf("%v; no session reset; reload and retry", err)
		return exitSkipped
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	if target == "" {
		target = st.Target()
	}
	agent := cfg.Loop.Agent
	if target != state.Primary {
		c, ok := cfg.FallbackSet.Find(target)
		if !ok {
			e.errf("no target %q: use primary or a fallback's id", target)
			return exitUsage
		}
		agent = c.Agent
	}
	targetDir := filepath.Join(cfg.Loop.StateDir, "targets", target)
	var resetter interface{ ResetSession() (bool, error) }
	h, ok := runner.New(agent, targetDir)
	switch {
	case agent.Adapter == "antigravity" && agent.Antigravity != nil:
		resetter = runner.NewAntigravity(runner.AntigravityConfig{}, targetDir)
	case agent.Adapter == "acp" && agent.ACP != nil:
		resetter = runner.NewGenericACP(runner.AntigravityConfig{}, targetDir)
	case agent.Adapter == "cursor" && agent.Cursor.ACP():
		resetter = runner.NewAntigravity(runner.AntigravityConfig{Profile: runner.ACPProfileGrok}, targetDir)
	case agent.Adapter == "cursor" && agent.Cursor != nil:
		resetter = runner.NewCursor(*agent.Cursor, targetDir)
	case !ok:
		e.errf("session reset applies to a headless agent that keeps a saved session (claude, codex, or an agent defined in configuration); target %s is %s, whose conversation looptender does not own", target, agent.Adapter)
		return exitUsage
	case !h.Spec().Capabilities.ExactResume:
		e.errf("target %s does not continue a session: every turn already starts a new conversation", target)
		return exitUsage
	default:
		resetter = h
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("session reset: controls unavailable; no session reset")
		return exitFailed
	}
	had, err := resetter.ResetSession()
	if errors.Is(err, runner.ErrTurnRunning) {
		e.errf("a turn is running on %s, or its turn state is busy; wait for it to end or stop it, then run this again", target)
		return exitFailed
	}
	if errors.Is(err, runner.ErrAntigravityResetUnconfirmed) {
		e.errf("the last turn on %s has an unconfirmed start; run looptender session clear-unconfirmed first, then run this again", target)
		return exitFailed
	}
	if errors.Is(err, runner.ErrAntigravityResetHeld) {
		e.errf("a permission request interrupted the last turn on %s and no check has recorded that hold yet; wait for the next check to record it, then run this again", target)
		return exitFailed
	}
	if err != nil {
		e.errf("session reset: the saved session could not be removed: %v", err)
		return exitFailed
	}

	firstSessionAfterReset(cfg, target, had)
	report := sessionResetReport{SchemaVersion: 1, Type: "session_reset", Loop: cfg.Loop.Name, Target: target, HadSession: had, By: "terminal", Holds: []string{}}
	operation := sessionResetByTerminal
	extra := map[string]any{"hadSession": had, "by": "terminal"}
	if caller != "" {
		report.By, operation = "thread", sessionResetByThread
		extra["by"], extra["thread"] = "thread", caller
	}
	for _, hold := range []struct {
		name string
		on   bool
	}{{"disabled", !ctl.Enabled}, {"paused", ctl.Paused}, {"stop", ctl.Stop}, {"awaitingUser", ctl.AwaitingUser}, {"completed", ctl.Completed}} {
		if hold.on {
			report.Holds = append(report.Holds, hold.name)
		}
	}
	report.Message = fmt.Sprintf("the next turn on %s starts a new conversation", target)
	if !had {
		report.Message = fmt.Sprintf("no session was saved for %s; its next turn starts a new conversation", target)
	}
	if len(report.Holds) > 0 {
		report.Message += "; nothing is sent while the loop is held, so run looptender resume when you are ready"
	}
	if err := state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "session_reset", Reason: note, Target: target, Extra: extra}); err != nil {
		e.errf("session reset: done; event history write failed; diagnostic evidence is incomplete")
		return exitFailed
	}
	if asJSON {
		b, _ := json.MarshalIndent(report, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
	} else {
		fmt.Fprintf(e.stdout, "%s: session reset; %s\n", cfg.Loop.Name, report.Message)
	}
	gate := incident.Gate(ctl.Gate())
	if err := incident.Append(cfg.Loop.StateDir, incident.Record{Kind: "control", CheckStartedAt: time.Now().UTC(), Build: version,
		ControlBefore: gate, ControlAfter: gate,
		ControlChange: &incident.ControlChange{Operation: operation, SaveObservedAt: time.Now().UTC(), OwnerPresentBefore: ctl.Ownership != nil, OwnerPresentAfter: ctl.Ownership != nil}}); err != nil {
		e.errf("session reset: done; incident history write failed; diagnostic evidence is incomplete")
		return exitFailed
	}
	return exitOK
}
