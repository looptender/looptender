package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
)

func goalCommand(e env, args []string) int {
	if len(args) > 0 && args[0] == "duplicates" {
		return goalDuplicatesCommand(e, args[1:])
	}
	if len(args) == 0 {
		e.errf("usage: looptender goal create|revise|show [-c config] [--file private.json] [--id ID --revision N] [--json] [--private]; looptender goal duplicates --help")
		return exitUsage
	}
	cmd := args[0]
	if cmd != "create" && cmd != "revise" && cmd != "show" {
		e.errf("goal: expected create, revise, show, or duplicates")
		return exitUsage
	}
	fs := flag.NewFlagSet("goal "+cmd, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", configFlagHelp("configuration path"))
	file := fs.String("file", "", "private JSON goal specification (create/revise)")
	id := fs.String("id", "", "expected goal identity (revise)")
	revision := fs.Uint64("revision", 0, "expected current revision (revise)")
	asJSON := fs.Bool("json", false, "machine-readable summary")
	private := fs.Bool("private", false, "show the complete private record and history as JSON")
	incarnation := fs.String("owner-incarnation", "", "expected incarnation of this loop's local claim (non-BB coordinator; create/revise)")
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 || (cmd == "show" && (*file != "" || *id != "" || *revision != 0)) || (cmd != "show" && (*file == "" || *private)) || (cmd == "create" && (*id != "" || *revision != 0)) || (cmd == "revise" && (*id == "" || *revision == 0)) {
		e.errf("goal: invalid flags; create/revise need --file, revise also needs --id and --revision; --private is only for show")
		return exitUsage
	}
	if !configDefault(e, "goal", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("goal: configuration unavailable or invalid; check the configuration privately")
		return exitUsage
	}
	local := cfg.Loop.Adapter == "antigravity"
	if (*incarnation != "") != (local && cmd != "show") {
		e.errf("goal: --owner-incarnation is required for, and only for, create/revise on a loop owned by a local claim")
		return exitUsage
	}
	if cmd == "show" {
		g, err := control.LoadGoal(cfg.Loop.StateDir)
		if err != nil {
			e.errf("%v", err)
			return exitFailed
		}
		if g == nil {
			e.errf("no goal recorded")
			return exitFailed
		}
		if *private {
			b, _ := json.MarshalIndent(g, "", "  ")
			fmt.Fprintln(e.stdout, string(b))
		} else {
			printGoal(e, g.Summary(), *asJSON)
		}
		return exitOK
	}
	// Never place task text in flags, errors, run history, or reports.
	info, statErr := os.Stat(*file)
	if statErr != nil || !info.Mode().IsRegular() {
		e.errf("goal input must be a readable regular file")
		return exitUsage
	}
	f, err := os.Open(*file)
	if err != nil {
		e.errf("cannot read goal input file")
		return exitUsage
	}
	info, statErr = f.Stat()
	if statErr != nil || !info.Mode().IsRegular() {
		f.Close()
		e.errf("goal input must be a regular file")
		return exitUsage
	}
	b, err := io.ReadAll(io.LimitReader(f, control.GoalInputLimit+1))
	f.Close()
	if err != nil {
		e.errf("cannot read goal input file")
		return exitUsage
	}
	spec, err := control.ParseGoalSpec(b)
	if err != nil {
		e.errf("%v", err)
		return exitUsage
	}
	l, err := acquireWithin(e.ctx, cfg.Loop.StateDir, goalLockWait)
	if err != nil {
		return goalLockError(e, cmd, err)
	}
	defer l.Release()
	if err := cfg.CheckSources(); err != nil {
		e.errf("configuration changed or unavailable; no goal saved; reload and retry")
		return exitSkipped
	}
	var g *control.Goal
	if local {
		// The claim must match this configuration and the named incarnation;
		// WriteGoalLocal re-checks it under the control lock.
		o, oerr := localAssignmentOwner(cfg)
		if oerr != nil || o.Incarnation != *incarnation {
			e.errf("goal: this loop's local claim is missing, changed or not the named incarnation; no goal saved")
			return exitFailed
		}
		g, err = control.WriteGoalLocal(cfg.Loop.StateDir, cfg.Loop.Name, os.Getenv("BB_THREAD_ID"), o, spec, *id, *revision)
	} else {
		g, err = control.WriteGoal(cfg.Loop.StateDir, cfg.Loop.Name, os.Getenv("BB_THREAD_ID"), spec, *id, *revision)
	}
	if err != nil {
		return goalLockError(e, cmd, err)
	}
	printGoal(e, g.Summary(), *asJSON)
	return exitOK
}

// goalLockWait is how long goal create and revise wait for the loop's check
// lock, which the daemon holds for the length of a check and other commands
// hold while they change the loop, before giving up.
var goalLockWait = 5 * time.Second

// goalLockError reports a goal edit that could not take a loop lock. A lock
// another process holds is brief, so it says who holds it and that running
// the command again in a few seconds is the fix (exit 75); any other error
// is reported as before.
func goalLockError(e env, cmd string, err error) int {
	if !errors.Is(err, lock.ErrHeld) {
		return ownershipError(e, err)
	}
	e.errf("goal %s: the loop's lock is held by the daemon (during a check) or by another looptender command; it is held only briefly. No goal was saved; run the same command again in a few seconds.", cmd)
	return exitSkipped
}

func printGoal(e env, g control.GoalSummary, asJSON bool) {
	if asJSON {
		b, _ := json.MarshalIndent(g, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return
	}
	fmt.Fprintf(e.stdout, "goal: %s revision %d (%s; metadata only)\n", g.ID, g.Revision, g.State)
}
