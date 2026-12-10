package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
)

const (
	accountUsageDefaultCadence    = 15 * time.Minute
	accountUsageDefaultJitter     = 3 * time.Minute
	accountUsageDefaultStopAfter  = 6
	accountUsageDefaultReview     = time.Minute
	accountUsageDefaultRetryAfter = 6 * time.Hour
	accountUsageShellRouteAfter   = 24 * time.Hour
)

const (
	usageDefaultDeviceOff     = "device_off"
	usageDefaultAccountOff    = "account_off"
	usageDefaultUnsupported   = "unsupported_provider"
	usageDefaultOptIn         = "opt_in_provider"
	usageDefaultNeedsReview   = "needs_review"
	usageDefaultUnverifiable  = "selection_unverifiable"
	usageDefaultNoProgram     = "program_missing"
	usageDefaultByPerson      = "granted_by_person"
	usageDefaultAlready       = "already_granted"
	usageDefaultStoppedReason = "stopped_after_failures"
	usageDefaultNoReader      = "no_usage_reader"
	usageDefaultPaidOnly      = "paid_probe_only"
	usageDefaultNoGrok        = "grok_missing"
	usageReadShellRoute       = "shell_route"
)

type usageDefaultCandidate struct {
	Status         string
	Bound          bool
	Supported      bool
	ByDefault      bool
	SignInOptional bool
	SignInSeparate bool
	ReaderMissing  bool
	Stamped        bool
	AccountOff     bool
	HasGrant       bool
	DefaultGrant   bool
	GrantMatches   bool
	Stopped        bool
	RetryDue       bool
	Reader         string
	ProgramMissing bool
}

func usageDefaultGrant(deviceOff bool, c usageDefaultCandidate) (bool, string) {
	switch {
	case deviceOff:
		return false, usageDefaultDeviceOff
	case c.AccountOff:
		return false, usageDefaultAccountOff
	case !c.Supported:
		if c.Reader != "" {
			return false, c.Reader
		}
		return false, usageDefaultUnsupported
	case !c.ByDefault:
		return false, usageDefaultOptIn
	case c.ProgramMissing:
		return false, usageDefaultNoProgram
	case !c.Bound || c.Status == accounts.StatusNeedsReview:
		return false, usageDefaultNeedsReview
	case c.ReaderMissing:
		return false, usageDefaultNoGrok
	case !c.SignInSeparate && !c.SignInOptional && c.Status != accounts.StatusSignedIn:
		if c.Status == "" {
			return false, accounts.StatusNotChecked
		}
		return false, c.Status
	case !c.SignInSeparate && c.SignInOptional && c.Status != accounts.StatusSignedIn && c.Status != accounts.StatusUnsupported && c.Status != accounts.StatusNotChecked && c.Status != "":
		return false, c.Status
	case !c.Stamped:
		return false, usageDefaultUnverifiable
	case c.HasGrant && !c.DefaultGrant && c.GrantMatches:
		return false, usageDefaultByPerson
	case c.HasGrant && c.GrantMatches && c.Stopped && !c.RetryDue:
		return false, usageDefaultStoppedReason
	case c.HasGrant && c.GrantMatches && !c.Stopped:
		return false, usageDefaultAlready
	}
	return true, ""
}

func usageDefaultProvider(provider string) bool {
	return provider == "codex" || provider == "claude-code" || provider == "antigravity" || provider == "cursor"
}

func usageDefaultSignInOptional(provider string) bool {
	return provider == "antigravity"
}

func usageDefaultSignInSeparate(provider string) bool {
	return provider == "cursor"
}

func usageDefaultReader(provider string) string {
	if provider == "claude-code" {
		return usageDefaultPaidOnly
	}
	return usageDefaultNoReader
}

func usageDefaultRetryAfter(reason string) time.Duration {
	if reason == usageReadShellRoute {
		return accountUsageShellRouteAfter
	}
	return accountUsageDefaultRetryAfter
}

func usageDefaultRetryDue(reason string, stoppedAt, at time.Time) bool {
	return !usageReadCannotHeal(reason) && !at.Before(stoppedAt.Add(usageDefaultRetryAfter(reason)))
}

func usageDefaultRetrying(f accounts.UsageRefresh, id, grant string) bool {
	for _, s := range f.Stopped {
		if s.ID == id && s.Grant != grant {
			return true
		}
	}
	return false
}

func usageDefaultKeeps(reason string) bool {
	return reason == usageDefaultAlready || reason == usageDefaultStoppedReason
}

func usageReadCannotHeal(reason string) bool {
	switch reason {
	case "unverified_cli", "isolation_unavailable", "unsupported", "unsupported_provider",
		"no_account", "api_key", "account_type", "output_limit", "unknown_bucket", "unknown_windows":
		return true
	}
	return false
}

func usageDefaultStops(failures int, reason string) bool {
	return usageReadCannotHeal(reason) || reason == usageReadShellRoute || failures >= accountUsageDefaultStopAfter
}

func usageDefaultJitter(id string, at time.Time) time.Duration {
	h := sha256.New()
	h.Write([]byte(id))
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(at.Unix()))
	h.Write(b[:])
	n := binary.BigEndian.Uint64(h.Sum(nil)[:8])
	return time.Duration(n%uint64(accountUsageDefaultJitter/time.Second+1)) * time.Second
}

func usageDefaultDelay(failures int, id string, at time.Time) time.Duration {
	delay := accountUsageDefaultCadence
	for n := 0; n < failures && delay < time.Hour; n++ {
		delay *= 2
	}
	if delay > time.Hour {
		delay = time.Hour
	}
	return delay + usageDefaultJitter(id, at)
}

func accountUsageDefaultCandidates(dir string, env []string, at time.Time) (ids []string, cands map[string]usageDefaultCandidate, selections map[string]accountQuotaSelection, refresh accounts.UsageRefresh, ok bool) {
	refresh, err := accounts.LoadUsageRefresh(dir)
	if err != nil {
		return nil, nil, nil, refresh, false
	}
	catalog, err := accounts.Load(dir)
	if err != nil {
		return nil, nil, nil, refresh, false
	}
	polling, err := accounts.LoadUsagePolling(dir)
	if err != nil {
		return nil, nil, nil, refresh, false
	}
	view := accounts.Project(catalog, at)
	accounts.AttachQuota(&view, accounts.QuotaViews(dir, catalog, env, at))
	cands, selections = map[string]usageDefaultCandidate{}, map[string]accountQuotaSelection{}
	for _, card := range view.Cards {
		c := usageDefaultCandidate{Status: card.Status.State, Supported: panelQuotaProviderSupported(card.Provider), ByDefault: usageDefaultProvider(card.Provider), SignInOptional: usageDefaultSignInOptional(card.Provider), SignInSeparate: usageDefaultSignInSeparate(card.Provider), AccountOff: refresh.AccountOff(card.ID)}
		if !c.Supported {
			c.Reader = usageDefaultReader(card.Provider)
		}
		s, err := accountQuotaCapture(dir, card.ID, env)
		if err == nil {
			c.Bound = true
			c.Stamped = accountUsageStamp(s) != ""
			selections[card.ID] = s
		} else if _, bound := accounts.Bound(catalog, entryOf(catalog, card.ID), env); bound {
			c.Bound = true
		}
		c.ReaderMissing = errors.Is(err, errGrokProgramAbsent)
		c.ProgramMissing = accounts.ProgramMissing(entryOf(catalog, card.ID))
		for _, p := range polling.Entries {
			if p.ID != card.ID {
				continue
			}
			c.HasGrant = true
			c.DefaultGrant = refresh.DefaultGrant(p.ID, p.Grant)
			c.GrantMatches = err == nil && accountUsageMatches(p, s)
			var stop accounts.UsageStopped
			stop, c.Stopped = refresh.StoppedFor(p.ID, p.Grant)
			c.RetryDue = c.Stopped && c.GrantMatches && usageDefaultRetryDue(stop.Reason, stop.At, at)
		}
		ids = append(ids, card.ID)
		cands[card.ID] = c
	}
	return ids, cands, selections, refresh, true
}

func entryOf(f accounts.File, id string) accounts.Entry {
	if e := accounts.Find(&f, id); e != nil {
		return *e
	}
	return accounts.Entry{}
}

func accountUsageDefaultWork(dir string, env []string, at time.Time) bool {
	ids, cands, _, refresh, ok := accountUsageDefaultCandidates(dir, env, at)
	if !ok {
		return false
	}
	for _, id := range ids {
		if grant, _ := usageDefaultGrant(refresh.Off, cands[id]); grant {
			return true
		}
	}
	return false
}

func accountUsageDefaultReviewGrants(dir string, env []string, now func() time.Time) {
	at := now().UTC()
	ids, cands, selections, refresh, ok := accountUsageDefaultCandidates(dir, env, at)
	if !ok {
		return
	}
	for _, id := range ids {
		c := cands[id]
		grant, reason := usageDefaultGrant(refresh.Off, c)
		switch {
		case grant:
			s := selections[id]
			if c.RetryDue {
				_ = retryAccountUsageDefault(dir, s, at)
			} else {
				_ = grantAccountUsageDefault(dir, s, at)
			}
		case c.HasGrant && c.DefaultGrant && !usageDefaultKeeps(reason):
			_ = revokeAccountUsageDefault(dir, id)
		}
	}
	polling, err := accounts.LoadUsagePolling(dir)
	if err != nil {
		return
	}
	for _, p := range polling.Entries {
		if _, listed := cands[p.ID]; !listed && refresh.DefaultGrant(p.ID, p.Grant) {
			_ = revokeAccountUsageDefault(dir, p.ID)
		}
	}
}

var usageDefaultGrantStep func()

func grantAccountUsageDefault(dir string, s accountQuotaSelection, at time.Time) error {
	return grantAccountUsageDefaultAs(dir, s, at, false)
}

func retryAccountUsageDefault(dir string, s accountQuotaSelection, at time.Time) error {
	return grantAccountUsageDefaultAs(dir, s, at, true)
}

func grantAccountUsageDefaultAs(dir string, s accountQuotaSelection, at time.Time, retry bool) error {
	stamp := accountUsageStamp(s)
	if stamp == "" {
		return accounts.ErrChanged
	}
	grant, err := panelRandom(16)
	if err != nil {
		return err
	}
	id := s.Entry.ID
	wrote := false
	err = accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		if f.Off || f.AccountOff(id) {
			return accounts.ErrChanged
		}
		if usageDefaultGrantStep != nil {
			usageDefaultGrantStep()
		}
		if err := accounts.UpdateUsagePolling(dir, func(p *accounts.UsagePolling) error {
			entries := p.Entries[:0]
			for _, e := range p.Entries {
				if e.ID != id {
					entries = append(entries, e)
				} else if !f.DefaultGrant(e.ID, e.Grant) && accountUsageMatches(e, s) {
					return accounts.ErrChanged
				}
			}
			p.Entries = append(entries, accounts.UsagePoll{ID: id, Revision: s.Entry.Revision, Binding: s.Bound, Executable: stamp, Grant: grant, NextAt: at.Add(usageDefaultJitter(id, at))})
			return nil
		}); err != nil {
			return err
		}
		wrote = true
		f.Granted = append(withoutGrant(f.Granted, id), accounts.UsageDefaultGrant{ID: id, Grant: grant})
		if !retry {
			f.Stopped = withoutStopped(f.Stopped, id)
		}
		return nil
	})
	if err != nil && wrote {
		_ = accounts.UpdateUsagePolling(dir, func(p *accounts.UsagePolling) error {
			entries := p.Entries[:0]
			for _, e := range p.Entries {
				if e.ID != id || e.Grant != grant {
					entries = append(entries, e)
				}
			}
			p.Entries = entries
			return nil
		})
	}
	return err
}

func revokeAccountUsageDefault(dir, id string) error {
	return accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		if err := accounts.UpdateUsagePolling(dir, func(p *accounts.UsagePolling) error {
			entries := p.Entries[:0]
			for _, e := range p.Entries {
				if e.ID != id || !f.DefaultGrant(e.ID, e.Grant) {
					entries = append(entries, e)
				}
			}
			p.Entries = entries
			return nil
		}); err != nil {
			return err
		}
		f.Granted = withoutGrant(f.Granted, id)
		f.Stopped = withoutStopped(f.Stopped, id)
		return nil
	})
}

func withoutGrant(in []accounts.UsageDefaultGrant, id string) []accounts.UsageDefaultGrant {
	out := []accounts.UsageDefaultGrant{}
	for _, g := range in {
		if g.ID != id {
			out = append(out, g)
		}
	}
	return out
}

func withoutStopped(in []accounts.UsageStopped, id string) []accounts.UsageStopped {
	out := []accounts.UsageStopped{}
	for _, s := range in {
		if s.ID != id {
			out = append(out, s)
		}
	}
	return out
}

func setAccountUsageOff(dir, id string, off bool) error {
	return usageSettingsRetry(func() error { return setAccountUsageOffOnce(dir, id, off) })
}

func clearAccountUsageOff(dir, id string) (bool, error) {
	was := false
	err := usageSettingsRetry(func() error {
		return accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
			kept := []string{}
			was = false
			for _, x := range f.AccountsOff {
				if x != id {
					kept = append(kept, x)
				} else {
					was = true
				}
			}
			f.AccountsOff = kept
			return nil
		})
	})
	return was, err
}

func setAccountUsageOffOnce(dir, id string, off bool) error {
	return accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		kept := []string{}
		for _, x := range f.AccountsOff {
			if x != id {
				kept = append(kept, x)
			}
		}
		if off {
			kept = append(kept, id)
		}
		f.Granted = withoutGrant(f.Granted, id)
		f.AccountsOff = kept
		f.Stopped = withoutStopped(f.Stopped, id)
		return nil
	})
}

var errUsageRevokeIncomplete = errors.New("default grants not all removed yet")

func setAccountUsageDeviceOff(dir string, off bool) error {
	return usageSettingsRetry(func() error { return setAccountUsageDeviceOffOnce(dir, off) })
}

func setAccountUsageDeviceOffOnce(dir string, off bool) error {
	err := accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error { f.Off = off; return nil })
	if errors.Is(err, accounts.ErrInvalid) && off {
		if err := accounts.ReplaceUsageRefreshOff(dir); err != nil {
			return err
		}
		return accounts.UpdateUsagePolling(dir, func(p *accounts.UsagePolling) error { p.Entries = []accounts.UsagePoll{}; return nil })
	}
	if err != nil || !off {
		return err
	}
	refresh, err := accounts.LoadUsageRefresh(dir)
	if err != nil {
		return errUsageRevokeIncomplete
	}
	for _, g := range refresh.Granted {
		id := g.ID
		if err := usageSettingsRetry(func() error { return revokeAccountUsageDefault(dir, id) }); err != nil {
			return errUsageRevokeIncomplete
		}
	}
	return nil
}

func noteAccountUsageRead(dir string, r accounts.UsageRead) {
	_ = accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		f.Reads = append(f.Reads, r)
		return nil
	})
}

func accountUsageReadWorked(v accounts.QuotaView, err error) bool {
	return err == nil && v.State == "reported" && v.FailedRefreshAt == nil
}

func clearAccountUsageStop(dir, id string) {
	f, err := accounts.LoadUsageRefresh(dir)
	if err != nil {
		return
	}
	if len(withoutStopped(f.Stopped, id)) == len(f.Stopped) {
		return
	}
	_ = usageSettingsRetry(func() error {
		return accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
			f.Stopped = withoutStopped(f.Stopped, id)
			return nil
		})
	})
}

func usageSettingsRetry(change func() error) error {
	var err error
	for range 50 {
		if err = change(); !errors.Is(err, lock.ErrHeld) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}
