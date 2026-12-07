package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/lock"
)

type ownerLease struct {
	thread     string
	generation uint64
	identity   string
}

func leaseOf(f control.File) *ownerLease {
	l := &ownerLease{identity: os.Getenv("BB_THREAD_ID")}
	if f.Ownership != nil {
		l.thread = f.Ownership.ThreadID
		l.generation = f.Ownership.Generation
	}
	return l
}

var errOwnershipMoved = errors.New("loop ownership changed; this daemon has handed off and must exit")

func leaseFollows(lease ownerLease, identity string, f control.File) bool {
	owner := f.Ownership
	if owner.Follows(lease.thread, lease.generation) {
		return true
	}
	return lease.thread == "" && lease.generation == 0 && owner != nil && owner.Generation == 1 && owner.Previous == nil &&
		owner.Followed == nil && f.BBTarget == "" && (identity == "" || identity == owner.ThreadID)
}

func checkOwnership(stateDir string, lease *ownerLease) error {
	if err := control.CheckControlPath(stateDir); err != nil {
		return err
	}
	f, err := control.Load(stateDir)
	if err != nil {
		return err
	}
	if lease != nil {
		if err := control.CheckOwner(f, "", false); err != nil {
			return err
		}
		current := leaseOf(f)
		if current.thread != lease.thread || current.generation != lease.generation {
			if !leaseFollows(*lease, lease.identity, f) {
				return errOwnershipMoved
			}
			lease.thread, lease.generation = current.thread, current.generation
		}
		return nil
	}
	return control.CheckOwner(f, os.Getenv("BB_THREAD_ID"), false)
}

func checkSupervision(stateDir string, lease *ownerLease) error {
	err := checkOwnership(stateDir, lease)
	if err == nil || lease != nil || !errors.Is(err, control.ErrOwnerConflict) {
		return err
	}
	f, lerr := control.Load(stateDir)
	if lerr == nil && f.Ownership.FollowedFrom(os.Getenv("BB_THREAD_ID")) {
		return nil
	}
	return err
}

func firstLease(leases []*ownerLease) *ownerLease {
	if len(leases) > 0 {
		return leases[0]
	}
	return nil
}

func validateOwner(stateDir string, takeOver bool) error {
	if _, err := os.Stat(stateDir); errors.Is(err, os.ErrNotExist) {
		return control.CheckOwner(control.File{}, os.Getenv("BB_THREAD_ID"), takeOver)
	} else if err != nil {
		return err
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return err
	}
	defer l.Release()
	if err := control.CheckControlPath(stateDir); err != nil {
		return err
	}
	f, err := control.Load(stateDir)
	if err != nil {
		return err
	}
	if err := control.CheckTransferReady(f); err != nil {
		return err
	}
	return control.CheckOwner(f, os.Getenv("BB_THREAD_ID"), takeOver)
}

func bindDaemonOwner(stateDir string, takeOver bool) (*ownerLease, error) {
	l, err := lock.Acquire(stateDir)
	if err != nil {
		return nil, err
	}
	defer l.Release()
	if takeOver {
		f, err := updateControlWithHistory(stateDir, "daemon_takeover", func(f *control.File) error { return control.ClaimOwner(f, os.Getenv("BB_THREAD_ID"), true) })
		if err != nil {
			return nil, err
		}
		return leaseOf(f), nil
	}
	if err := validateOwner(stateDir, false); err != nil {
		f, lerr := control.Load(stateDir)
		if !errors.Is(err, control.ErrOwnerConflict) || lerr != nil || !f.Ownership.FollowedFrom(os.Getenv("BB_THREAD_ID")) {
			return nil, err
		}
	}
	f, err := control.Load(stateDir)
	if err != nil {
		return nil, err
	}
	return leaseOf(f), nil
}

func ownershipError(e env, err error) int {
	e.errf("ownership: %v", err)
	if errors.Is(err, lock.ErrHeld) {
		return exitSkipped
	}
	return exitFailed
}

var takeoverLockWait = 5 * time.Second

var lockRetried func()

func acquireWithin(ctx context.Context, stateDir string, wait time.Duration) (*lock.Lock, error) {
	deadline := time.Now().Add(wait)
	for {
		l, err := lock.Acquire(stateDir)
		if err == nil || !errors.Is(err, lock.ErrHeld) || !time.Now().Before(deadline) {
			return l, err
		}
		if lockRetried != nil {
			lockRetried()
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func identityHash(thread string) string {
	if thread == "" {
		return ""
	}
	h := sha256.Sum256([]byte("looptender-daemon-identity\x00" + thread))
	return hex.EncodeToString(h[:8])
}

func publishLease(monitor *daemoninfo.Server, lease *ownerLease) {
	if lease == nil {
		return
	}
	monitor.SetOwner(daemoninfo.Owner{Bound: lease.thread != "", Generation: lease.generation, Identity: identityHash(lease.identity)})
}

func reportRunningDaemon(e env, stateDir, loop string, before *control.Ownership, f control.File, earlier *daemoninfo.Snapshot) {
	after := f.Ownership
	if after == nil || (before != nil && before.ThreadID == after.ThreadID && before.Generation == after.Generation) {
		return
	}
	var snap daemoninfo.Snapshot
	if earlier != nil {
		snap = *earlier
	} else {
		var err error
		if snap, err = daemoninfo.Query(e.ctx, stateDir); err != nil {
			return
		}
	}
	fix := fmt.Sprintf("Nothing supervises %s until one starts: run looptender start --background from this BB thread (or from a terminal with no BB_THREAD_ID).", loop)
	if snap.Owner == nil {
		e.errf("warning: a supervisor is running for %s and its build does not say which owner it belongs to; if it was not started for this BB thread it will stop at its next control poll, and status will say so. %s", loop, fix)
		return
	}
	identityBytes, identityErr := hex.DecodeString(snap.Owner.Identity)
	if snap.Owner.Bound != (snap.Owner.Generation > 0) || snap.Owner.Generation > after.Generation ||
		identityErr != nil || (snap.Owner.Identity != "" && len(identityBytes) != 8) {
		e.errf("warning: a supervisor is running for %s, but its owner snapshot is inconsistent or newer than this command; cannot determine whether it keeps supervising. Check looptender status before starting another supervisor.", loop)
		return
	}
	if snap.Owner.Bound && snap.Owner.Generation == after.Generation {
		fmt.Fprintf(e.stdout, "the running supervisor keeps supervising %s for this owner\n", loop)
		return
	}
	lease := ownerLease{generation: snap.Owner.Generation}
	if snap.Owner.Bound {
		lease.thread = "bound"
	}
	identity := ""
	if snap.Owner.Identity != "" {
		identity = "other"
		if snap.Owner.Identity == identityHash(after.ThreadID) {
			identity = after.ThreadID
		}
	}
	if leaseFollows(lease, identity, f) {
		fmt.Fprintf(e.stdout, "the running supervisor keeps supervising %s for this owner\n", loop)
		return
	}
	e.errf("warning: the running supervisor for %s is bound to the loop's earlier owner and will stop at its next control poll. %s", loop, fix)
}
