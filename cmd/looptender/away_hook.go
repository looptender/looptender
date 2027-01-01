package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

const awayHookUsage = "usage: looptender away hook print claude-code"

const (
	awayHookStarterLimit = 2 * time.Second
	awayHookTurnAge      = time.Minute
	awayHookOwnSend      = 2 * time.Minute
	awayHookClockSkew    = 2 * time.Second
	awayHookMaxSessions  = 4096
)

var awayHookLimit = 4 * time.Second

func awayHookCommand(e env, args []string) int {
	if len(args) == 2 && args[0] == "print" && args[1] == away.HookClaude {
		return writeClaudeCodeHookSettings(e, away.HookSettings())
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(e.stdout, awayHookUsage)
		return exitOK
	}
	e.errf("%s", awayHookUsage)
	return exitUsage
}

func awayLineHook(e env, args []string) int {
	fs := flag.NewFlagSet("away line", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	harness := fs.String("hook", "", "run as a harness hook: claude-code")
	event := fs.String("event", "", "turn or start")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *harness != away.HookClaude || (*event != away.HookEventTurn && *event != away.HookEventStart) {
		return exitOK
	}
	owned, text := make(chan struct{}), make(chan string, 1)
	ctx, cancel := context.WithTimeout(e.ctx, awayHookLimit)
	defer cancel()
	go func() {
		out := ""
		defer func() {
			if recover() != nil {
				out = ""
			}
			text <- out
		}()
		found, supervised := awayHookLoop()
		if found == nil {
			return
		}
		close(owned)
		out = awayHookText(ctx, *found, supervised, *event)
	}()
	select {
	case out := <-text:
		fmt.Fprint(e.stdout, out)
	case <-ctx.Done():
		select {
		case <-owned:
			fmt.Fprint(e.stdout, away.TurnUnknown)
		default:
		}
	}
	return exitOK
}

func awayHookLoop() (found *session.Supervisor, supervised bool) {
	if os.Getenv(nativelane.EnvLaneID) != "" {
		return nil, false
	}
	dir, exists, err := session.Lookup()
	if err != nil || !exists {
		return nil, false
	}
	var list []session.Supervisor
	thread := os.Getenv("BB_THREAD_ID")
	marked := session.CleanPath(firstNonEmptyText(os.Getenv(control.SupervisedLoopVar), os.Getenv("KEEPGOING_SUPERVISED_LOOP")))
	id := session.Identity{Kind: "bb", ID: thread}
	switch {
	case thread != "":
		recorded, err := session.Recorded(dir, id)
		if err != nil {
			return nil, false
		}
		for _, s := range recorded {
			if last, _, ok := session.LastSupervised(dir, s.StateDir); ok && last == id {
				list = append(list, s)
			}
		}
	case marked != "":
		supervised = true
		for _, s := range session.All(dir, awayHookMaxSessions) {
			if session.CleanPath(s.StateDir) == marked {
				list = append(list, s)
			}
		}
	}
	if len(list) != 1 {
		return nil, false
	}
	return &list[0], supervised
}

func awayHookCurrent(cfg *config.Config, thread string) bool {
	c, err := control.Load(cfg.Loop.StateDir)
	if err != nil || control.CheckTransferReady(c) != nil || control.CheckOwner(c, thread, false) != nil {
		return false
	}
	if c.BBTarget != "" && c.BBTarget != bbThreadOf(cfg) {
		return false
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil || st.PendingOwnerMove != nil {
		return false
	}
	active, _, missing := currentTargetThread(cfg, st)
	return missing == "" && active == thread && cfg.CheckSources() == nil
}

func awayHookText(ctx context.Context, s session.Supervisor, supervised bool, event string) string {
	cfg, err := config.Load(s.Config)
	if err != nil || session.CleanPath(cfg.Loop.StateDir) != session.CleanPath(s.StateDir) {
		return away.TurnUnknown
	}
	thread := os.Getenv("BB_THREAD_ID")
	if !supervised && !awayHookCurrent(cfg, thread) {
		return ""
	}
	line := awayTurnText(cfg.Loop, "")
	if strings.HasPrefix(line, away.TurnUnknown) {
		return away.TurnUnknown
	}
	if line == away.TurnNone || supervised || event != away.HookEventTurn {
		return line
	}
	ctx, cancel := context.WithTimeout(ctx, awayHookStarterLimit)
	defer cancel()
	from := awayHookStarter(ctx, cfg.Loop, thread)
	line = awayTurnText(cfg.Loop, from)
	if !awayHookCurrent(cfg, thread) {
		return ""
	}
	if strings.HasPrefix(line, away.TurnUnknown) {
		return away.TurnUnknown
	}
	return line
}

func awayHookStarter(ctx context.Context, loop config.Loop, thread string) string {
	set := config.BB{}
	if loop.Agent.BB != nil {
		set = *loop.Agent.BB
	}
	set.Thread = thread
	turn, ok := bb.New(set).WithStateDir(loop.StateDir).LatestTurnStart(ctx)
	if !ok {
		return ""
	}
	return awayStarterOf(turn, loop.StateDir, awayNow().UTC())
}

func awayStarterOf(turn bb.TurnStart, stateDir string, now time.Time) string {
	if turn.At.IsZero() || now.Sub(turn.At) > awayHookTurnAge || turn.At.Sub(now) > awayHookClockSkew {
		return ""
	}
	switch {
	case turn.Initiator == "agent":
		return away.FromAgent
	case turn.Initiator != "user" || turn.Source != "tell":
		return ""
	}
	own, err := awayOwnSendAt(stateDir, turn.At)
	switch {
	case err != nil:
		return ""
	case own:
		return away.FromLooptender
	}
	return away.FromPerson
}

func awayOwnSendAt(stateDir string, at time.Time) (bool, error) {
	ledger, err := state.LoadLedger(stateDir)
	if err != nil {
		return false, err
	}
	st, err := state.Load(stateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	near := func(sent time.Time) bool {
		return !sent.IsZero() && sent.Sub(at) <= awayHookClockSkew && at.Sub(sent) <= awayHookOwnSend
	}
	if near(st.LastSendAttemptAt) {
		return true, nil
	}
	for _, p := range ledger.Pending {
		if p.ToAgent() && near(p.At) {
			return true, nil
		}
	}
	return false, nil
}
