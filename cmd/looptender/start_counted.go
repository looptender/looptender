package main

import (
	"context"
	"encoding/json"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

const (
	plainStartLaunchReason = "coordinator_launch_refused"
	plainStartNotRecorded  = "the launch could not be recorded, so nothing is started"
	plainStartNotEnabled   = "the start from a terminal did not turn supervision on"
	plainStartRefused      = "the start from a terminal was refused before a supervisor ran"
)

type startNothingRanKey struct{}

func withStartNothingRan(ctx context.Context, refused *bool) context.Context {
	return context.WithValue(ctx, startNothingRanKey{}, refused)
}

func startNothingRan(ctx context.Context) {
	if refused, ok := ctx.Value(startNothingRanKey{}).(*bool); ok {
		*refused = true
	}
}

type launchCountedKey struct{}

func withLaunchCounted(ctx context.Context) context.Context {
	return context.WithValue(ctx, launchCountedKey{}, true)
}

func launchCounted(ctx context.Context) bool {
	counted, _ := ctx.Value(launchCountedKey{}).(bool)
	return counted || studioCoordinatorLaunchRun(ctx)
}

var plainStartLaunch = terminalCoordinatorLaunch

func plainStartSlot(e env, cfg *config.Config, ready startReady, asJSON bool) (*coordinatorLaunchSlot, bool) {
	if ready != nil || launchCounted(e.ctx) {
		return nil, true
	}
	if first, err := startOpensFirstSession(cfg); !first && err == nil {
		return nil, true
	}
	slot, why := plainStartLaunch()
	if why == "" {
		if err := slot.begin(terminalCoordinatorLaunchEntry(cfg.Loop.Name, "", state.Primary, cfg.Loop.Agent.Account, "")); err != nil {
			slot.Release()
			why = plainStartNotRecorded
		}
	}
	if why == "" {
		return slot, true
	}
	e.errf("start refused, nothing changed: loop %s has no agent session yet, so this start counts as a coordinator launch: %s. Run the same command again later.", cfg.Loop.Name, why)
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "failed", ExitCode: exitFailed, Reason: plainStartLaunchReason})
	}
	return nil, false
}

func startAdmitsFirstSession(e env, cfg *config.Config, ready startReady, slot *coordinatorLaunchSlot) (admitted, ok bool) {
	if ready != nil || (slot == nil && !launchCounted(e.ctx)) {
		return false, true
	}
	if first, err := startOpensFirstSession(cfg); !first && err == nil {
		return false, true
	}
	by := firstSessionByStart
	if studioCoordinatorLaunchRun(e.ctx) {
		by = firstSessionByStudio
	}
	if err := saveFirstSession(cfg.Loop.StateDir, firstSessionRecord{AdmittedAt: coordinatorLaunchNow().UTC(), By: by, Admitted: true, Counted: true}); err != nil {
		_ = slot.end(coordinatorLaunchFailed, plainStartNotRecorded)
		e.errf("start refused: %s.", firstSessionUnsaved)
		return false, false
	}
	return true, true
}
