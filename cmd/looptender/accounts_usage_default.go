package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
)

// Usage updates that are on by default. A connected account whose sign-in a
// person checked, whose selection still holds here and whose provider has a
// model-free reader gets a polling grant without a click, unless the device
// switch or the account's own switch is off. Everything else is the existing
// opt-in worker: the same reader, locks, reservation and owners. A matching grant a
// person made keeps its own cadence and is never replaced or removed here.
const (
	// accountUsageDefaultCadence is how often a default grant is read. A
	// five-hour window moves a few percent in this time at most, and it is
	// three short provider processes an hour for an account nobody asked to
	// watch closely. A person's own grant stays at accountUsageCadence.
	accountUsageDefaultCadence = 15 * time.Minute
	// accountUsageDefaultJitter spreads accounts so they do not start
	// together; it is added to every wait, never subtracted, so the floor
	// between two reads of one account is the cadence itself.
	accountUsageDefaultJitter = 3 * time.Minute
	// accountUsageDefaultStopAfter is how many reads in a row may fail
	// before default updates stop for that account until a person acts:
	// with the backoff below, about four and a half hours.
	accountUsageDefaultStopAfter = 6
	// accountUsageDefaultReview is how often the worker looks for accounts
	// to grant or revoke. It reads local files only.
	accountUsageDefaultReview = time.Minute
	// accountUsageDefaultRetryAfter is how long default updates that stopped
	// after failures that waiting can change (a timeout, a status the
	// provider did not give) stay stopped before one more read is tried by
	// default. That read is the whole budget of the retry: if it fails too,
	// they stop again for as long. So an account left stopped by a night
	// without network starts again on its own, at no more than four reads
	// a day while the failures last.
	accountUsageDefaultRetryAfter = 6 * time.Hour
)

// Fixed reasons a default grant is not issued. They are shown, never matched
// on by a decision.
const (
	usageDefaultDeviceOff     = "device_off"
	usageDefaultAccountOff    = "account_off"
	usageDefaultUnsupported   = "unsupported_provider"
	usageDefaultOptIn         = "opt_in_provider"
	usageDefaultNeedsReview   = "needs_review"
	usageDefaultUnverifiable  = "selection_unverifiable"
	usageDefaultByPerson      = "granted_by_person"
	usageDefaultAlready       = "already_granted"
	usageDefaultStoppedReason = "stopped_after_failures"
	// usageDefaultNoReader: the provider offers no structured usage or
	// quota reading at all, free or paid (Grok Build, BB, other).
	usageDefaultNoReader = "no_usage_reader"
	// usageDefaultPaidOnly: on this platform the only usage reading for
	// the provider is a probe, a small paid request, which is never made by
	// default.
	usageDefaultPaidOnly = "paid_probe_only"
)

// usageDefaultCandidate is what is known of one account, from local records
// only: the card's status from the last sign-in check, whether its binding
// holds in this process, whether its provider has a model-free reader here,
// whether its files could be verified, and what grant it has.
type usageDefaultCandidate struct {
	Status         string // accounts.Status* of the card
	Bound          bool   // the selection's binding holds in this environment
	Supported      bool   // a model-free reader exists for the provider on this platform
	ByDefault      bool   // that reader verifies what program it is about to run before querying usage
	SignInOptional bool   // provider has no sign-in check and is allowed once bound/stamped
	Stamped        bool   // the executable and directories could be verified
	AccountOff     bool   // a person turned updates off for this account
	HasGrant       bool   // usage-polling.json has an entry for the account
	DefaultGrant   bool   // that entry was issued by default
	GrantMatches   bool   // that entry still matches the selection
	Stopped        bool   // default updates stopped for that entry after failures
	RetryDue       bool   // that stop was for a failure waiting can change, its wait is over, and the grant still matches
	Reader         string // why Supported is false: usageDefaultNoReader or usageDefaultPaidOnly
}

// usageDefaultGrant says whether a default grant is issued for c now, and
// the fixed reason when it is not. It is a pure function. A grant is issued
// only for a bound, supported, verifiable account with both switches on, that
// has no matching person grant and no matching default grant. Providers whose
// reader cannot verify what program they are about to invoke stay opt-in via
// usageDefaultProvider. Providers without a sign-in check are rejected unless
// SignInOptional allows them once bound (Antigravity). When an existing grant
// (default or manual) no longer matches because the executable updated in
// place and everything else holds, a default grant is issued again; one that
// stopped after failures stays stopped until its selection changes or a person
// turns updates on, except that a stop for a failure waiting can change is
// retried by default once its wait is over (RetryDue).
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
	case !c.Bound || c.Status == accounts.StatusNeedsReview:
		return false, usageDefaultNeedsReview
	case !c.SignInOptional && c.Status != accounts.StatusSignedIn:
		if c.Status == "" {
			return false, accounts.StatusNotChecked
		}
		return false, c.Status
	case c.SignInOptional && c.Status != accounts.StatusSignedIn && c.Status != accounts.StatusUnsupported && c.Status != accounts.StatusNotChecked && c.Status != "":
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

// usageDefaultProvider says whether a provider's usage read may be granted by
// default. It may only when the reader verifies what program it is about to
// run before speaking to it: Codex's calls app-server status, Claude Code's
// stages only the inspected binary digest, and Antigravity's verifies agy's
// --version token before running --print /usage in read-only plan mode. A new
// provider stays off this list until its reader has such a check.
func usageDefaultProvider(provider string) bool {
	return provider == "codex" || provider == "claude-code" || provider == "antigravity"
}

func usageDefaultSignInOptional(provider string) bool {
	return provider == "antigravity"
}

// usageDefaultReader says, for a provider with no model-free reader on this
// platform, why: Claude Code has one only on macOS arm64, and elsewhere its
// only reading is a paid probe; Grok Build, BB and other agents offer no
// structured usage reading at all.
func usageDefaultReader(provider string) string {
	if provider == "claude-code" {
		return usageDefaultPaidOnly
	}
	return usageDefaultNoReader
}

// usageDefaultRetryDue says whether default updates that stopped with
// reason at stoppedAt are tried once more at at: only for a failure that
// waiting can change, and only after accountUsageDefaultRetryAfter.
func usageDefaultRetryDue(reason string, stoppedAt, at time.Time) bool {
	return !usageReadCannotHeal(reason) && !at.Before(stoppedAt.Add(accountUsageDefaultRetryAfter))
}

// usageDefaultRetrying says whether the default grant id/grant is the retry
// after an earlier stop: the stop is kept on record, under the grant that
// stopped, until a read of the new grant works. A failed read of a retry
// stops it again at once.
func usageDefaultRetrying(f accounts.UsageRefresh, id, grant string) bool {
	for _, s := range f.Stopped {
		if s.ID == id && s.Grant != grant {
			return true
		}
	}
	return false
}

// usageDefaultKeeps says whether an existing default grant stays in place
// when usageDefaultGrant declined with reason. It stays only when it is
// simply already there, or stopped (so the reason stays visible). For every
// other reason (a switch turned off, a sign-in no longer reported, a
// selection that needs review) the default grant is revoked: nothing is read
// for an account that is no longer eligible.
func usageDefaultKeeps(reason string) bool {
	return reason == usageDefaultAlready || reason == usageDefaultStoppedReason
}

// usageReadCannotHeal says a failed read's reason will not change by waiting:
// the selected program is not one the reader accepts, its isolation cannot be
// established, its reply is not understood, or the account is of a kind that
// has no subscription windows. Reading again would only repeat it.
func usageReadCannotHeal(reason string) bool {
	switch reason {
	case "unverified_cli", "isolation_unavailable", "unsupported", "unsupported_provider", "schema_unavailable",
		"no_account", "api_key", "account_type", "output_limit", "unknown_bucket", "unknown_windows":
		return true
	}
	return false
}

// usageDefaultStops says whether default updates stop for an account after a
// read failed with reason, the failures-th failure in a row. A provider's
// refusal cannot be told from another failed status read (provider text is
// discarded), so the rule is a budget: no failure of any kind is retried
// without end.
func usageDefaultStops(failures int, reason string) bool {
	return usageReadCannotHeal(reason) || failures >= accountUsageDefaultStopAfter
}

// usageDefaultJitter is a wait of zero up to accountUsageDefaultJitter for
// id at at, the same for the same arguments. It needs no random source and
// keeps no state.
func usageDefaultJitter(id string, at time.Time) time.Duration {
	h := sha256.New()
	h.Write([]byte(id))
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(at.Unix()))
	h.Write(b[:])
	n := binary.BigEndian.Uint64(h.Sum(nil)[:8])
	return time.Duration(n%uint64(accountUsageDefaultJitter/time.Second+1)) * time.Second
}

// usageDefaultDelay is the wait before the next read of a default grant
// after failures failures in a row: the cadence, doubled per failure up to
// an hour, plus the jitter. It is never under the cadence.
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

// accountUsageDefaultCandidates gathers, from local files only, what
// usageDefaultGrant needs for every account in the catalog. ok is false when
// the catalog or either settings record cannot be read: nothing is then
// granted or revoked.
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
		c := usageDefaultCandidate{Status: card.Status.State, Supported: panelQuotaProviderSupported(card.Provider), ByDefault: usageDefaultProvider(card.Provider), SignInOptional: usageDefaultSignInOptional(card.Provider), AccountOff: refresh.AccountOff(card.ID)}
		if !c.Supported {
			c.Reader = usageDefaultReader(card.Provider)
		}
		s, err := accountQuotaCapture(dir, card.ID, env)
		if err == nil {
			c.Bound = true
			c.Stamped = accountUsageStamp(s) != ""
			selections[card.ID] = s
		} else if _, bound := accounts.Bound(catalog, entryOf(catalog, card.ID), env); bound {
			c.Bound = true // bound, but its files could not be verified
		}
		for _, p := range polling.Entries {
			if p.ID != card.ID {
				continue
			}
			c.HasGrant = true
			c.DefaultGrant = refresh.DefaultGrant(p.ID, p.Grant)
			c.GrantMatches = err == nil && accountUsageMatches(p, s)
			var stop accounts.UsageStopped
			stop, c.Stopped = refresh.StoppedFor(p.ID, p.Grant)
			// Only a grant that still matches is retried: a changed selection
			// gets a fresh grant with the full failure budget, wait or not.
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

// accountUsageDefaultWork reports, from local files only, whether a worker
// has anything to do by default: an account a default grant would be issued
// for. It writes nothing and starts nothing.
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

// accountUsageDefaultReviewGrants issues and revokes default grants. It is
// called by the elected worker only. It contacts no provider: it reads the
// catalog and saved records, and writes the two settings records. A failure
// to write leaves things as they were.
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
	// A default grant for an account that left the catalog goes too.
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

// usageDefaultGrantStep, when set by a test, runs inside
// grantAccountUsageDefault while the refresh lock is held and before the
// polling entry is written: the moment a person's switch must not slip into.
var usageDefaultGrantStep func()

// grantAccountUsageDefault writes a default grant for s: a polling entry
// bound to the selection as it is now, first due after its jitter, and a
// note in the refresh record that the grant is a default one. Both are
// written under the refresh lock, which every switch a person has also
// takes, and the switches are read again inside it. So a device or account
// switch turned off is either seen here, and nothing is granted, or comes
// after both writes and finds the grant with its note. A matching person
// grant is never replaced; a stale manual entry whose executable updated in
// place while the selection still holds is replaced by the new default grant
// when eligible. If the note
// cannot be saved after the entry was written, the entry is taken out again:
// an entry without its note would read as a person's grant.
func grantAccountUsageDefault(dir string, s accountQuotaSelection, at time.Time) error {
	return grantAccountUsageDefaultAs(dir, s, at, false)
}

// retryAccountUsageDefault is grantAccountUsageDefault for an account whose
// default updates stopped and whose wait is over: the stop stays on record,
// under the grant that stopped, so that the new grant's first failed read
// stops it again (usageDefaultRetrying), and a working read clears it.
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
			return accounts.ErrChanged // turned off since it was looked at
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
					return accounts.ErrChanged // a matching person grant appeared: theirs stays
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

// revokeAccountUsageDefault removes the default grant of id, and only a
// default one: an entry whose grant is not the one on record as default is a
// person's and is left alone. The record is read, the entry removed and the
// note dropped under the refresh lock, so a person making the grant their
// own in between is seen.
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

// setAccountUsageOff records a person's choice for one account: off adds it
// to the accounts that get no default updates, on removes it. Either way an
// earlier stop after failures is forgotten: the person has looked.
func setAccountUsageOff(dir, id string, off bool) error {
	return usageSettingsRetry(func() error { return setAccountUsageOffOnce(dir, id, off) })
}

// clearAccountUsageOff takes the account's off mark away and nothing else,
// and reports whether there was one. It is the first step of a person
// turning updates on: whatever grant is there keeps its note until the
// person's own grant has been written, and a refused grant puts the mark
// back.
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
		// Off: the grant is gone. On: the grant is now the person's own.
		f.Granted = withoutGrant(f.Granted, id)
		f.AccountsOff = kept
		f.Stopped = withoutStopped(f.Stopped, id)
		return nil
	})
}

// errUsageRevokeIncomplete says the device switch was saved as off but a
// default grant could not be removed just now. Nothing is read under it
// meanwhile: the poller honours the switch, and the next review removes it.
var errUsageRevokeIncomplete = errors.New("default grants not all removed yet")

// setAccountUsageDeviceOff turns default usage updates off or on for this
// device. Turning them off revokes every default grant at once; grants a
// person made are not touched. When the record cannot be read, off replaces
// it with a new record that says off, so a person can always get to "off";
// which grants were default ones is then unknown, so every automatic grant
// is removed with it, a person's own included, and they turn theirs on again.
// On never replaces an unreadable record.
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

// noteAccountUsageRead adds one automatic read to the record a person can
// see. A failure to save it changes nothing else.
func noteAccountUsageRead(dir string, r accounts.UsageRead) {
	_ = accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		f.Reads = append(f.Reads, r)
		return nil
	})
}

// usageSettingsRetry runs a person's settings change again for a short,
// bounded time while a worker holds a settings lock for one of its own brief
// writes. The locks do not wait; without this a click could be refused
// because a worker happened to be saving a read. Any other error, and the
// lock still held after about a second, is returned as it is.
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
