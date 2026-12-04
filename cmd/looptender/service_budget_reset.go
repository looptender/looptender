package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/servicebudget"
	"github.com/looptender/looptender/internal/state"
)

// This command never calls a manager, starts supervision or clears loop controls.
func serviceBudgetCommand(e env, args []string, h serviceHost) (code int) {
	if len(args) == 0 || (args[0] != "status" && args[0] != "reset") {
		e.errf("usage: looptender service budget status|reset -c config [--expect digest]")
		return exitUsage
	}
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || (h.platform != "darwin" && h.platform != "linux") {
		return exitFailed
	}
	op := args[0]
	fs := flag.NewFlagSet("service budget "+op, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", "configuration path")
	expect := fs.String("expect", "", "reset: exact journal digest from budget status")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || *path == "" || op == "reset" && !servicebudget.ValidDigest(*expect) || op == "status" && *expect != "" {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("service budget: configuration unavailable")
		return exitFailed
	}
	dir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		return exitFailed
	}
	canonical, err := filepath.Abs(*path)
	if err == nil {
		canonical, err = filepath.EvalSymlinks(canonical)
	}
	if err != nil {
		return exitFailed
	}
	if op == "reset" {
		// Fixed nonwaiting order. No liveness observation substitutes for the locks.
		var held []*lock.Lock
		defer func() {
			for i := len(held) - 1; i >= 0; i-- {
				if held[i].Release() != nil {
					e.errf("service budget: lock release uncertain; inspect exact committed state")
					code = exitFailed
				}
			}
		}()
		for _, n := range []string{lock.Service, lock.Daemon, lock.Tick} {
			l, e := lock.AcquireNamed(dir, n)
			if e != nil {
				return exitFailed
			}
			held = append(held, l)
		}
		cfg, err = config.Load(canonical)
		if err != nil || !budgetConfigBound(cfg, dir) {
			return exitFailed
		}
		cb, present, readErr := readBudgetServiceFile(filepath.Join(dir, control.FileName))
		var c control.File
		if readErr != nil || !present || servicebudget.DecodeStrict(cb, &c, false) != nil {
			return exitFailed
		}
		// Keep the existing missing-state/primary convention, but never use the
		// hold-clearer's error fallback to turn malformed state into permission.
		sb, present, readErr := readBudgetServiceFile(filepath.Join(dir, state.FileName))
		var st state.File
		if readErr != nil || present && (!bytes.HasPrefix(bytes.TrimSpace(sb), []byte("{")) || json.Unmarshal(sb, &st) != nil) {
			return exitFailed
		}
		if checkHoldClearer(cfg, os.Getenv("BB_THREAD_ID")) != nil || checkOwnership(dir, nil) != nil || checkTransferSources(cfg, false) != nil {
			return exitFailed
		}
	}
	p, exists, err := readBudgetServicePlan(h, dir)
	if err != nil || !exists || p.SchemaVersion != 2 || p.Config != canonical {
		return exitFailed
	}
	r, b, err := readServiceBudget(dir, p)
	if err != nil {
		e.errf("service budget: unavailable; no reset performed")
		return exitFailed
	}
	if op == "status" {
		state := "armed"
		if r.Held {
			state = "held"
		}
		fmt.Fprintf(e.stdout, "service budget: %s; reservations %d/%d; window %ds; digest %s\n", state, len(r.Entries), p.BudgetMax, p.BudgetWindow, budgetDigest(b))
		return exitOK
	}
	if budgetDigest(b) != *expect {
		return exitFailed
	}
	s, err := servicebudget.ReadClock()
	if err != nil {
		return exitFailed
	}
	next, err := servicebudget.Reset(serviceBudgetPolicy(p), r, servicePlanBinding(p), s)
	if err != nil {
		return exitFailed
	}
	if e.ctx.Err() != nil {
		return exitFailed
	}
	if err = saveServiceBudget(dir, next); err != nil {
		e.errf("service budget: reset publication unavailable; inspect exact committed state")
		return exitFailed
	}
	fmt.Fprintln(e.stdout, "Service budget reset; no supervision started and loop controls unchanged.")
	return exitOK
}
