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

var usageDefaultIdleText = map[string]string{
	usageDefaultDeviceOff:      "Poll usage: off for this device",
	usageDefaultAccountOff:     "Poll usage: off for this account",
	usageDefaultUnsupported:    "Poll usage: no model-free usage read for this provider here",
	usageDefaultNeedsReview:    "Usage updates not running: this selection needs review",
	usageDefaultUnverifiable:   "Usage updates not running: the selected program or directory could not be verified",
	usageDefaultNoProgram:      "Usage updates not running: the selected program no longer exists. Select the current one with looptender accounts update; updates then start on their own",
	accounts.StatusNotSignedIn: "Usage updates not running: not signed in",
	accounts.StatusNotChecked:  "Usage updates not running: check this account once to turn them on",
	accounts.StatusCheckFailed: "Usage updates not running: the last sign-in check failed",
	usageDefaultOptIn:          "Poll usage: off · not on by default for this provider; turn it on here if you want it",
	accounts.StatusUnsupported: "Poll usage: off · sign-in is not checked for this provider, so it is not on by default",
	usageDefaultStoppedReason:  "Usage updates stopped after failed reads",
	usageDefaultNoReader:       "Poll usage: unavailable · this provider offers no structured usage or quota reading, free or paid, so nothing is read",
	usageDefaultPaidOnly:       "Poll usage: off · on this platform the only usage reading for this provider is a probe, a small paid request, which is never made automatically",
	usageDefaultNoGrok:         "Usage updates not running: the grok command was not found on PATH. Updates start on their own once it is installed",
}

var usageDefaultPausedWhy = map[string]string{
	usageDefaultDeviceOff:      "default updates are off for this device",
	usageDefaultNeedsReview:    "the selection needs review",
	usageDefaultUnverifiable:   "the selected program or directory could not be verified",
	usageDefaultNoProgram:      "the selected program no longer exists",
	accounts.StatusNotSignedIn: "it is not signed in",
	accounts.StatusNotChecked:  "its sign-in has not been checked",
	accounts.StatusCheckFailed: "the last sign-in check failed",
	usageDefaultUnsupported:    "there is no model-free usage read for this provider here",
	usageDefaultNoReader:       "there is no usage read for this provider",
	usageDefaultPaidOnly:       "the only usage read for this provider here is a paid probe",
	usageDefaultOptIn:          "this provider is not on by default",
	usageDefaultNoGrok:         "the grok command was not found on PATH",
	accounts.StatusUnsupported: "sign-in is not checked for this provider",
}

func usageDefaultPausedHeals(reason string) bool {
	switch reason {
	case usageDefaultNeedsReview, usageDefaultUnverifiable, usageDefaultNoProgram, usageDefaultNoGrok, accounts.StatusNotSignedIn, accounts.StatusNotChecked, accounts.StatusCheckFailed:
		return true
	}
	return false
}

func usageStoppedText(stop accounts.UsageStopped) string {
	if stop.Reason == usageReadShellRoute {
		return "No usage reading on this install: Grok answered on its shell route, which gives none. Checked again once a day, and at once when the grok program changes"
	}
	if usageReadCannotHeal(stop.Reason) {
		return "Usage updates stopped after failed reads. Waiting will not change this. They start again after a successful read, when the selected program or its selection changes, or when you turn them on again here."
	}
	return "Usage updates stopped after failed reads. One more read is tried on its own six hours after the stop, or turn them on again here."
}

func attachAccountUsageUpdating(view *accounts.View, dir string, env []string, at time.Time) {
	settings, err := accounts.LoadUsagePolling(dir)
	_, cands, _, refresh, defaultsOK := accountUsageDefaultCandidates(dir, env, at)
	for i := range view.Cards {
		c := &view.Cards[i]
		status := &accounts.UsageUpdating{State: "off", Text: "Poll usage: off"}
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
					status.Text = "Poll usage: on by default · starts while the menu or a non-offline panel/dock is running"
					break
				}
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
					status.Text = "Poll usage: on by default · one more read after an earlier stop, while the menu or a non-offline panel/dock is running"
					break
				}
				status.State = "stopped"
				status.Text = usageStoppedText(stopped)
				if !usageReadCannotHeal(stopped.Reason) {
					next := stopped.At.Add(usageDefaultRetryAfter(stopped.Reason))
					status.NextAt = &next
				}
				break
			}
			status.NextAt = &p.NextAt
			status.State = "waiting"
			status.Text = "Usage updates paused: keep the menu or a non-offline panel/dock running"
			if settings.SchedulerAt != nil && !settings.SchedulerAt.After(at) && at.Sub(*settings.SchedulerAt) <= time.Minute {
				status.State = "enabled"
				status.Text = "Poll usage: enabled · checks at least 5 minutes apart"
				if byDefault {
					status.Text = "Poll usage: on by default · checks about every 15 minutes"
					if accountUsageInUse(dir, at)[c.ID] {
						status.Text = "Poll usage: on by default · checks about every 5 minutes while a running loop or the account router uses this account"
					}
					if usageDefaultRetrying(refresh, p.ID, p.Grant) {
						status.Text = "Poll usage: on by default · trying again after an earlier stop; one failed read stops it again"
					}
				}
				if p.Failures > 0 {
					status.State = "backoff"
					status.Text = "Usage updates waiting after a failed fetch; earlier evidence retains its time"
					if q := c.Quota; q != nil && q.FailedRefreshReason == "quota_unavailable" {
						status.Reason = q.FailedRefreshReason
						status.Text = "Usage updates waiting: the last read worked, but the selected CLI context does not expose subscription quota. Earlier evidence retains its time; reads are retried."
					}
					if q := c.Quota; q != nil && q.FailedRefreshReason == usageReadShellRoute {
						status.Reason = q.FailedRefreshReason
						status.Text = usageStoppedText(accounts.UsageStopped{Reason: usageReadShellRoute})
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
			status.State = "default_pending"
			status.Text = "Poll usage: on by default · starts while the menu or a non-offline panel/dock is running"
			continue
		}
		status.Reason = reason
		if text := usageDefaultIdleText[reason]; text != "" {
			status.Text = text
		}
	}
}
