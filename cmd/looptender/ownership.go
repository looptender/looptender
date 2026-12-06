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

// A daemon binds to the claim it started with, including an unowned loop.
// Control generations prevent a handed-off daemon from becoming valid again.
type ownerLease struct {
	thread     string
	generation uint64
	// identity is the BB_THREAD_ID the daemon bound with ("" for none). It
	// is not part of the claim and never changes.
	identity string
}

// leaseOf is the claim in f, bound by the process's own BB thread identity.
func leaseOf(f control.File) *ownerLease {
	l := &ownerLease{identity: os.Getenv("BB_THREAD_ID")}
	if f.Ownership != nil {
		l.thread = f.Ownership.ThreadID
		l.generation = f.Ownership.Generation
	}
	return l
}

// errOwnershipMoved ends a daemon whose loop is now owned by a thread it does
// not belong to. The daemon records why it stopped (noteOwnershipStop).
var errOwnershipMoved = errors.New("loop ownership changed; this daemon has handed off and must exit")

// leaseFollows reports whether a daemon bound to lease, running with the BB
// thread identity identity ("" when a person or a scheduler started it),
// keeps supervising under owner instead of exiting. It does when every move
// since it bound was made by the supervisor itself, and when owner is the
// loop's first claim (the daemon bound to an unowned loop) and the daemon
// was started from no BB thread or from the claiming one. A daemon started
// without a thread identity may start on an owned loop, so it is not a
// competing owner of the claim made after it started either. An explicit
// claim that replaces an owner (enable --take-over, a later claim) still ends
// every daemon bound to the earlier owner, and so does a BB transfer, even of
// an unowned loop: its first claim has the same shape as an enable's, and
// the transfer is told apart by the BB target it binds (enable never sets
// one, and nothing clears ownership once it is recorded).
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
			// Every move since this daemon bound was made by the supervisor
			// itself, or was the loop's first claim and this daemon is no
			// other thread's: it follows the new owner instead of exiting.
			lease.thread, lease.generation = current.thread, current.generation
		}
		return nil
	}
	return control.CheckOwner(f, os.Getenv("BB_THREAD_ID"), false)
}

// checkSupervision is checkOwnership for a check, a wake poll or a daemon
// start, which supervise and control nothing. A thread that lost ownership
// to a move the supervisor made (a scheduled check that still carries its
// identity) may still run them; its control commands stay refused.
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

// Validation is advisory and read-only except for the private lock file. Claim
// operations recheck while holding both locks; no provider lookup is needed.
func validateOwner(stateDir string, takeOver bool) error {
	// No runtime directory means no recorded owner. Validation remains advisory;
	// enable and daemon always recheck under their locks before acting.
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

// Called after acquiring daemon.lock. Takeover never evicts a running daemon;
// enable --take-over can transfer its claim, then it exits at its next check.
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

// takeoverLockWait is how long enable --take-over waits for the check lock
// the old owner's supervisor holds during a check or control poll, as stop
// --immediately waits for a running check.
var takeoverLockWait = 5 * time.Second

// lockRetried, when set by a test, is called each time acquireWithin finds
// the lock held and is about to wait.
var lockRetried func()

// acquireWithin takes the loop's check lock, waiting up to wait while
// another process holds it. A lock still held after that is lock.ErrHeld,
// as it is from lock.Acquire; any other error is returned at once.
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

// identityHash is the short hash a daemon publishes of the BB_THREAD_ID it
// runs with, so a command can compare it with its own without either thread
// ID leaving the process; "" for none.
func identityHash(thread string) string {
	if thread == "" {
		return ""
	}
	h := sha256.Sum256([]byte("looptender-daemon-identity\x00" + thread))
	return hex.EncodeToString(h[:8])
}

// publishLease tells the daemon's diagnostics which claim it is bound to.
func publishLease(monitor *daemoninfo.Server, lease *ownerLease) {
	if lease == nil {
		return
	}
	monitor.SetOwner(daemoninfo.Owner{Bound: lease.thread != "", Generation: lease.generation, Identity: identityHash(lease.identity)})
}

// reportRunningDaemon says, after a command changed the loop's ownership,
// what happens to the daemon running for the loop: it keeps supervising, or
// it stops at its next control poll and nothing supervises the loop until
// one is started. A loop never goes from supervised to unsupervised without
// the command that caused it saying so.
//
// earlier is the daemon's answer from before the command wrote the new
// owner, when one answered. It is the one to judge by: a daemon that sees
// the new owner at its next control poll may stop before a query made now
// reaches it, and a query that finds nobody must not make the stop silent.
// Without it, the daemon is asked now.
func reportRunningDaemon(e env, stateDir, loop string, before *control.Ownership, f control.File, earlier *daemoninfo.Snapshot) {
	after := f.Ownership
	if after == nil || (before != nil && before.ThreadID == after.ThreadID && before.Generation == after.Generation) {
		return // ownership did not move: a running daemon is unaffected
	}
	var snap daemoninfo.Snapshot
	if earlier != nil {
		snap = *earlier
	} else {
		var err error
		if snap, err = daemoninfo.Query(e.ctx, stateDir); err != nil {
			return // no daemon answers: none is stopped by this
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
	// The daemon can adopt the saved claim before this query. Generations are
	// monotonic within this state directory; an already-current bound claim
	// does not need to follow an earlier one. Startup identity is not ownership.
	// This comparison describes the snapshot only and grants no control rights.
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
