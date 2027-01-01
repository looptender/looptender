package main

import (
	"errors"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/supervise"
)

func stopFromLastConfig(e env, cfg *config.Config, lease *ownerLease, changed ...bool) int {
	replaced := len(changed) > 0 && changed[0]
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "lock_held", "", false, "failed")
		e.errf("another tick holds the lock; skipping")
		return exitSkipped
	}
	if err != nil {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "lock_unavailable", "", false, "failed")
		e.errf("lock: %v", err)
		return exitFailed
	}
	defer l.Release()
	if err := checkOwnership(cfg.Loop.StateDir, lease); err != nil {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "ownership_unverified", "", false, "failed")
		return ownershipError(e, err)
	}
	if err := checkTransferRecord(cfg, true); err != nil {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "sources_unverified", "", false, "failed")
		e.errf("%v; no stop performed", err)
		return exitSkipped
	}
	if !supervise.StopReachable(cfg) {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "safety_guard", "", false, "failed")
		e.errf("the stop cannot reach bb from the last configuration read; no stop performed")
		return exitSkipped
	}
	if !replaced && !cfg.SourcesUnavailable() {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "sources_unverified", "", false, "failed")
		e.errf("configuration sources are readable or changed; no stop performed; reload and retry")
		return exitSkipped
	}
	readAt := cfg.ReadAt()
	if readAt.IsZero() {
		readAt = time.Now()
	}
	why := "cannot be read"
	if replaced {
		why = "changed in a folder the agent may write"
	}
	e.errf("the configuration file %s; carrying out the saved stop from the configuration read at %s", why, readAt.UTC().Format(time.RFC3339))
	opts := tickOptions(e, cfg, false)
	opts.StopOnly, opts.LastConfigReadAt = true, readAt
	res, err := supervise.Tick(e.ctx, cfg, opts)
	var claimed *session.ClaimedError
	if errors.As(err, &claimed) {
		e.errf("tick: %v", err)
		return exitSkipped
	}
	if err != nil {
		e.errf("tick: %v", err)
		if res.Recorded {
			return exitSkipped
		}
		return exitFailed
	}
	return exitOK
}
