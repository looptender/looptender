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
	usageDefaultNoReader:       "Keep usage updated: unavailable · this provider offers no structured usage or quota reading, free or paid, so nothing is read",
	usageDefaultPaidOnly:       "Keep usage updated: off · on this platform the only usage reading for this provider is a probe, a small paid request, which is never made automatically",
}

// usageDefaultNoReaderText is usageDefaultIdleText[usageDefaultNoReader]
// for providers named in it.
var usageDefaultNoReaderText = map[string]string{
	"cursor": "Keep usage updated: unavailable · Grok Build (formerly Cursor) offers no structured usage or quota reading, free or paid, so nothing is read",
}

// usageDefaultPausedWhy completes "the selection changed, and …" for a
// person's grant that no longer matches its selection and that the default
// cannot replace yet: why not, in a few words.
var usageDefaultPausedWhy = map[string]string{
	usageDefaultDeviceOff:      "default updates are off for this device",
	usageDefaultNeedsReview:    "the selection needs review",
	usageDefaultUnverifiable:   "the selected program or directory could not be verified",
	accounts.StatusNotSignedIn: "it is not signed in",
	accounts.StatusNotChecked:  "its sign-in has not been checked",
	accounts.StatusCheckFailed: "the last sign-in check failed",
	usageDefaultUnsupported:    "there is no model-free usage read for this provider here",
	usageDefaultNoReader:       "there is no usage read for this provider",
	usageDefaultPaidOnly:       "the only usage read for this provider here is a paid probe",
	usageDefaultOptIn:          "this provider is not on by default",
	accounts.StatusUnsupported: "sign-in is not checked for this provider",
}

// usageDefaultPausedHeals says whether a paused grant whose reason is
// reason is replaced by a default grant on its own once that reason clears.
func usageDefaultPausedHeals(reason string) bool {
	switch reason {
	case usageDefaultNeedsReview, usageDefaultUnverifiable, accounts.StatusNotSignedIn, accounts.StatusNotChecked, accounts.StatusCheckFailed:
		return true
	}
	return false
}

// usageStoppedText says why default updates stopped and what starts them
// again: one more read after a wait, for a failure that waiting can change;
// otherwise a change of program or selection, or a person.
func usageStoppedText(stop accounts.UsageStopped) string {
	text := "Usage updates stopped after failed reads (" + stop.Reason + ")"
	if usageReadCannotHeal(stop.Reason) {
		return text + "; waiting will not change this. They start again when the selected program or its selection changes, or when you turn them on again here"
	}
	return text + "; one more read is tried on its own six hours after the stop, or turn them on again here"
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
				grant, reason := usageDefaultGrant(refresh.Off, cands[c.ID])
				if grant {
					status.State = "default_pending"
					status.Text = "Keep usage updated: on by default · starts while the menu or a non-offline panel/dock is running"
					break
				}
				// Never a bare "paused": say why the default cannot take
				// over, and whether it will on its own.
				status.Reason = reason
				if why := usageDefaultPausedWhy[reason]; why != "" {
					status.Text = "Usage updates paused: the selection changed, and " + why
					if usageDefaultPausedHeals(reason) {
						status.Text += ". They start again on their own once that is resolved, or review and enable again"
					} else {
						status.Text += "; review and enable again"
					}
				}
				break
			}
			if stopped, ok := refresh.StoppedFor(p.ID, p.Grant); ok && byDefault {
				status.Reason = stopped.Reason
				if usageDefaultRetryDue(stopped.Reason, stopped.At, at) {
					status.State = "default_pending"
					status.Text = "Keep usage updated: on by default · one more read after an earlier stop (" + stopped.Reason + "), while the menu or a non-offline panel/dock is running"
					break
				}
				status.State = "stopped"
				status.Text = usageStoppedText(stopped)
				if !usageReadCannotHeal(stopped.Reason) {
					next := stopped.At.Add(accountUsageDefaultRetryAfter)
					status.NextAt = &next
				}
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
					if usageDefaultRetrying(refresh, p.ID, p.Grant) {
						status.Text = "Keep usage updated: on by default · trying again after an earlier stop; one failed read stops it again"
					}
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
		status.Reason = reason
		if text := usageDefaultIdleText[reason]; text != "" {
			status.Text = text
		}
		if text := usageDefaultNoReaderText[c.Provider]; reason == usageDefaultNoReader && text != "" {
			status.Text = text
		}
	}
}
