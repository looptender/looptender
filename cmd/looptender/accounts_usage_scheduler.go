package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
)

const accountUsageSchedulerInterval = 15 * time.Second

// Long-lived menu-owned children and non-offline panel/dock processes run this worker. Report
// collection (including native panel list) never executes provider IO. Each
// process is a standby; one catalog-wide OS lock elects the scheduler owner.
// The existing batch/per-selection guards and durable reservation remain a
// second fence across process shutdown, crash and manual reads.
func accountUsageScheduler(ctx context.Context, dir string, env []string, now func() time.Time, run accountQuotaRun, ticks <-chan time.Time) {
	accountUsageSchedulerMode(ctx, dir, env, now, run, ticks, false)
}
func accountUsageSchedulerMode(ctx context.Context, dir string, env []string, now func() time.Time, run accountQuotaRun, ticks <-chan time.Time, exitWhenUnused bool) {
	if ticks == nil {
		timer := time.NewTicker(accountUsageSchedulerInterval)
		defer timer.Stop()
		ticks = timer.C
	}
	var held *lock.Lock
	var identity os.FileInfo
	var lastDefault, lastReview time.Time
	defaultWork := false
	lockPath := filepath.Join(dir, "usage-scheduler.lock")
	defer func() {
		if held != nil {
			// Clear only while still owning the original lock, before releasing it.
			if cur, err := os.Stat(lockPath); err == nil && os.SameFile(identity, cur) {
				_ = accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error { f.SchedulerAt = nil; return nil })
			}
			held.Release()
		}
	}()
	for {
		if ctx.Err() != nil {
			return
		}

		// Work by default: an account a default grant would be issued for.
		// Looked for from local files only, at most once a minute.
		if at := now(); lastDefault.IsZero() || at.Sub(lastDefault) >= accountUsageDefaultReview || at.Before(lastDefault) {
			lastDefault, defaultWork = at, accountUsageDefaultWork(dir, env, at)
		}
		if exitWhenUnused && !defaultWork && !accountUsageHasGrant(dir, env) {
			return
		}
		f, err := accounts.LoadUsagePolling(dir)
		if err == nil && (len(f.Entries) > 0 || defaultWork) {
			if held == nil {
				held, err = accounts.UsageSchedulerGuard(dir)
				if err == nil {
					identity, err = os.Stat(lockPath)
				}
				if err != nil && held != nil {
					held.Release()
					held = nil
				}
			}
			if held != nil {
				cur, err := os.Stat(lockPath)
				if err != nil || !os.SameFile(identity, cur) {
					return
				}
				at := now().UTC()
				err = accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error { f.SchedulerAt = &at; return nil })
				if err == nil {
					// Only the elected owner issues and revokes default
					// grants, before it looks for due reads.
					if lastReview.IsZero() || at.Sub(lastReview) >= accountUsageDefaultReview || at.Before(lastReview) {
						lastReview = at
						accountUsageDefaultReviewGrants(dir, env, now)
						defaultWork = false
					}
					accountUsagePollDue(ctx, dir, env, now, run)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
	}
}

func startAccountUsageScheduler(ctx context.Context, directory string, offline bool) func() {
	return startAccountUsageSchedulerWith(ctx, directory, offline, time.Now, accountQuotaRead, nil)
}

func startAccountUsageSchedulerWith(ctx context.Context, directory string, offline bool, now func() time.Time, run accountQuotaRun, ticks <-chan time.Time) func() {
	child, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	dir, err := accountsDirectory(directory)
	if offline || err != nil {
		close(done)
	} else {
		go func() {
			defer close(done)
			accountUsageScheduler(child, dir, os.Environ(), now, run, ticks)
		}()
	}
	return func() { cancel(); <-done }
}

// usageDefaultIdleText words, for a card with no grant, why no usage updates
// run or that they are about to: one fixed sentence per reason.
var usageDefaultIdleText = map[string]string{
	usageDefaultDeviceOff:      "Keep usage updated: off for this device",
	usageDefaultAccountOff:     "Keep usage updated: off for this account",
	usageDefaultUnsupported:    "Keep usage updated: no model-free usage read for this provider here",
	usageDefaultNeedsReview:    "Usage updates not running: this selection needs review",
	usageDefaultUnverifiable:   "Usage updates not running: the selected program or directory could not be verified",
	accounts.StatusNotSignedIn: "Usage updates not running: not signed in",
	accounts.StatusNotChecked:  "Usage updates not running: check this account once to turn them on",
	accounts.StatusCheckFailed: "Usage updates not running: the last sign-in check failed",
	usageDefaultOptIn:          "Keep usage updated: off · not on by default for this provider; turn it on here if you want it",
	accounts.StatusUnsupported: "Keep usage updated: off · sign-in is not checked for this provider, so it is not on by default",
	usageDefaultStoppedReason:  "Usage updates stopped after failed reads",
}

// Projection performs file reads only. SchedulerAt is a recent owner heartbeat,
// not a successful provider timestamp, and is never presented as one.
//
// A card with no grant says what the default would do: nothing, with the
// reason, or (state default_pending) that updates start once a worker runs. A default grant is worded
// as on by default with its own cadence; one that stopped after failed reads
// says so with the fixed reason and how to start it again.
func attachAccountUsageUpdating(view *accounts.View, dir string, env []string, at time.Time) {
	settings, err := accounts.LoadUsagePolling(dir)
	_, cands, _, refresh, defaultsOK := accountUsageDefaultCandidates(dir, env, at)
	for i := range view.Cards {
		c := &view.Cards[i]
		status := &accounts.UsageUpdating{State: "off", Text: "Keep usage updated: off"}
		c.UsageUpdating = status
		if err != nil || !defaultsOK {
			status.State = "unavailable"
			status.Text = "Usage update settings unavailable"
			continue
		}
		granted := false
		for _, p := range settings.Entries {
			if p.ID != c.ID {
				continue
			}
			granted = true
			if refresh.AccountOff(p.ID) {
				// A grant left behind a pause (its removal has not happened
				// yet) is never read, so the card says off, not enabled.
				status.Text = usageDefaultIdleText[usageDefaultAccountOff]
				break
			}
			byDefault := refresh.DefaultGrant(p.ID, p.Grant)
			status.State = "paused"
			status.Text = "Usage updates paused: selection changed; review and enable again"
			selection, err := accountQuotaCapture(dir, p.ID, env)
			if err != nil || !panelQuotaProviderSupported(selection.Entry.Provider) || !accountUsageMatches(p, selection) {
				if grant, _ := usageDefaultGrant(refresh.Off, cands[c.ID]); grant {
					status.State = "default_pending"
					status.Text = "Keep usage updated: on by default · starts while the menu or a non-offline panel/dock is running"
				}
				break
			}
			if stopped, ok := refresh.StoppedFor(p.ID, p.Grant); ok && byDefault {
				status.Text = "Usage updates stopped after failed reads (" + stopped.Reason + "); check the account, then enable again"
				break
			}
			status.NextAt = &p.NextAt
			status.State = "waiting"
			status.Text = "Usage updates paused: keep the menu or a non-offline panel/dock running"
			if settings.SchedulerAt != nil && !settings.SchedulerAt.After(at) && at.Sub(*settings.SchedulerAt) <= time.Minute {
				status.State = "enabled"
				status.Text = "Keep usage updated: enabled · checks at least 5 minutes apart"
				if byDefault {
					status.Text = "Keep usage updated: on by default · checks about every 15 minutes"
				}
				if p.Failures > 0 {
					status.State = "backoff"
					status.Text = "Usage updates waiting after a failed fetch; earlier evidence retains its time"
					// The read worked but the provider gave no quota: say
					// that, not that the fetch failed.
					if q := c.Quota; q != nil && q.FailedRefreshReason == "quota_unavailable" {
						status.Reason = q.FailedRefreshReason
						status.Text = "Usage updates waiting: the last read worked, but the selected CLI context does not expose subscription quota. Earlier evidence retains its time; reads are retried."
					}
				}
			}
			break
		}
		if granted {
			continue
		}
		grant, reason := usageDefaultGrant(refresh.Off, cands[c.ID])
		if grant {
			// Not "waiting": that state says a grant is paused for want of a
			// scheduler. This account has no grant yet and nothing is paused.
			status.State = "default_pending"
			status.Text = "Keep usage updated: on by default · starts while the menu or a non-offline panel/dock is running"
			continue
		}
		if text := usageDefaultIdleText[reason]; text != "" {
			status.Text = text
		}
	}
}
