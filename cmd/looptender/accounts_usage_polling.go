package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

const accountUsageCadence = 5 * time.Minute

func accountUsageStamp(s accountQuotaSelection) string {
	h := sha256.New()
	for _, item := range []struct {
		path string
		info os.FileInfo
	}{{accountQuotaProgram(s), s.CLI}, {s.Entry.Workdir, s.Workdir}, {s.Entry.Directory, s.Directory}} {
		if item.info == nil && item.path == "" {
			continue
		}
		id, err := accountUsageIdentity(item.path, item.info)
		if err != nil {
			return ""
		}
		fmt.Fprintf(h, "%s\x00", id)
	}
	if s.CLI != nil {
		fmt.Fprintf(h, "%s\x00%d\x00%d\x00%d", accountQuotaProgram(s), s.CLI.Size(), s.CLI.ModTime().UnixNano(), s.CLI.Mode())
	}
	return hex.EncodeToString(h.Sum(nil))
}
func accountQuotaProgram(s accountQuotaSelection) string {
	if s.Program != "" {
		return s.Program
	}
	return s.Entry.CLI
}

func accountUsageMatches(p accounts.UsagePoll, s accountQuotaSelection) bool {
	stamp := accountUsageStamp(s)
	return stamp != "" && p.ID == s.Entry.ID && p.Revision == s.Entry.Revision && p.Binding == s.Bound && p.Executable == stamp
}
func accountUsagePollingCommand(e env, dir, id string, enable, disable, asJSON bool) int {
	if enable && disable || !panelAccountID.MatchString(id) {
		e.errf("accounts usage-polling: select --id and at most one of --enable/--disable")
		return exitUsage
	}
	if enable || disable {
		if err := setAccountUsagePolling(dir, id, enable, nil, os.Environ(), time.Now); err != nil {
			e.errf("accounts usage-polling: selection or private settings unavailable; nothing changed. If the settings cannot be read, --default off replaces them")
			return exitFailed
		}
	}

	f, err := accounts.LoadUsagePolling(dir)
	if err != nil {
		e.errf("accounts usage-polling: settings unavailable")
		return exitFailed
	}
	var selected *accounts.UsagePoll
	for i := range f.Entries {
		if f.Entries[i].ID == id {
			selected = &f.Entries[i]
		}
	}
	state := "off"
	if selected != nil {
		state = "on"
		s, err := accountQuotaCapture(dir, id, os.Environ())
		if err != nil || !accountUsageMatches(*selected, s) {
			state = "selection_changed"
		}
	}
	out := struct {
		SchemaVersion int        `json:"schemaVersion"`
		State         string     `json:"state"`
		NextAt        *time.Time `json:"nextAttemptAt,omitempty"`
		AttemptAt     *time.Time `json:"lastAttemptAt,omitempty"`
	}{SchemaVersion: 1, State: state}
	if selected != nil {
		out.NextAt = &selected.NextAt
		out.AttemptAt = selected.AttemptAt
	}
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(out)
	} else {
		fmt.Fprintf(e.stdout, "Automatic selected-context usage: %s\n", state)
		if state == "on" {
			fmt.Fprintln(e.stdout, "Keep the updated macOS menu or a non-offline panel/dock running to fetch model-free usage at least 5 minutes apart, with bounded failure backoff. No login or model request is started.")
		}
	}
	return exitOK
}

func accountUsageDeviceCommand(e env, dir, setting string, perAccount, asJSON bool) int {
	if perAccount || (setting != "" && setting != "on" && setting != "off") {
		e.errf("accounts usage-polling: --enable and --disable need --id; --default takes on or off")
		return exitUsage
	}
	if setting != "" {
		switch err := setAccountUsageDeviceOff(dir, setting == "off"); {
		case errors.Is(err, errUsageRevokeIncomplete):
			e.errf("accounts usage-polling: off is saved and nothing is read by default; a default grant could not be removed just now and goes at the next review")
		case err != nil && setting == "on":
			e.errf("accounts usage-polling: private settings unavailable; nothing changed. If the settings cannot be read, --default off replaces them")
			return exitFailed
		case err != nil:
			e.errf("accounts usage-polling: private settings unavailable; nothing changed")
			return exitFailed
		}
	}
	f, err := accounts.LoadUsageRefresh(dir)
	if err != nil {
		e.errf("accounts usage-polling: settings unavailable")
		return exitFailed
	}
	type read struct {
		At      time.Time `json:"at"`
		Account string    `json:"account"`
		Default bool      `json:"default"`
		Outcome string    `json:"outcome"`
		Reason  string    `json:"reason,omitempty"`
	}
	out := struct {
		SchemaVersion   int    `json:"schemaVersion"`
		Default         string `json:"default"`
		AccountsOff     int    `json:"accountsOff"`
		DefaultGrants   int    `json:"defaultGrants"`
		Stopped         int    `json:"stopped"`
		DefaultInterval string `json:"defaultInterval"`
		InUseInterval   string `json:"inUseInterval"`
		Reads           []read `json:"reads"`
	}{SchemaVersion: 1, Default: "on", AccountsOff: len(f.AccountsOff), DefaultGrants: len(f.Granted), Stopped: len(f.Stopped), DefaultInterval: accountUsageDefaultCadence.String(), InUseInterval: accountUsageInUseCadence.String(), Reads: []read{}}
	if f.Off {
		out.Default = "off"
	}
	catalog, _ := accounts.Load(dir)
	for _, r := range f.Reads {
		out.Reads = append(out.Reads, read{At: r.At, Account: catalog.Handle(r.ID), Default: r.Default, Outcome: r.Outcome, Reason: r.Reason})
	}
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(out)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Usage updates by default: %s for this device\n", out.Default)
	if out.Default == "on" {
		fmt.Fprintf(e.stdout, "Connected Codex and Claude Code accounts that are signed in, connected Antigravity accounts, and Grok Build (formerly Cursor) accounts where grok is on PATH, whose selection holds here are read about every %s while the menu or a non-offline panel/dock is running, and about every %s while a running loop or the account router uses the account. No login, probe or model request is started. Turn it off with --default off, or for one account with --id ACCOUNT_ID --disable.\n", accountUsageDefaultCadence, accountUsageInUseCadence)
	}
	fmt.Fprintf(e.stdout, "Accounts turned off: %d; default grants: %d; stopped after failed reads: %d\n", out.AccountsOff, out.DefaultGrants, out.Stopped)
	if len(out.Reads) == 0 {
		fmt.Fprintln(e.stdout, "Automatic reads on record: none")
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Automatic reads on record (last %d):\n", len(out.Reads))
	for _, r := range out.Reads {
		kind := "enabled by a person"
		if r.Default {
			kind = "by default"
		}
		line := fmt.Sprintf("  %s  account %s  %s  %s", r.At.UTC().Format(time.RFC3339), r.Account, kind, r.Outcome)
		if r.Reason != "" {
			line += " (" + r.Reason + ")"
		}
		fmt.Fprintln(e.stdout, line)
	}
	return exitOK
}

func accountUsagePollDue(ctx context.Context, dir string, env []string, now func() time.Time, run accountQuotaRun) {
	f, err := accounts.LoadUsagePolling(dir)
	if err != nil || len(f.Entries) == 0 {
		return
	}
	guard, err := accounts.UsagePollGuard(dir)
	if err != nil {
		return
	}
	defer guard.Release()
	f, err = accounts.LoadUsagePolling(dir)
	if err != nil {
		return
	}
	inUse := accountUsageInUse(dir, now().UTC())
	sort.SliceStable(f.Entries, func(i, j int) bool {
		return accountUsageDueAt(f.Entries[i], inUse[f.Entries[i].ID]).Before(accountUsageDueAt(f.Entries[j], inUse[f.Entries[j].ID]))
	})
	batch, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	count := 0
	for _, p := range f.Entries {
		at := now().UTC()
		if batch.Err() != nil || count >= 2 {
			return
		}
		if accountUsageDueAt(p, inUse[p.ID]).After(at) {
			continue
		}
		if p.AttemptAt != nil && p.AttemptAt.After(at) {
			continue
		}
		s, err := accountQuotaCapture(dir, p.ID, env)
		if err != nil || !accountUsageMatches(p, s) || !panelQuotaProviderSupported(s.Entry.Provider) {
			continue
		}
		refresh, refreshErr := accounts.LoadUsageRefresh(dir)
		if refreshErr != nil {
			continue
		}
		byDefault := refresh.DefaultGrant(p.ID, p.Grant)
		if refresh.AccountOff(p.ID) {
			continue
		}
		if byDefault {
			if _, stopped := refresh.StoppedFor(p.ID, p.Grant); stopped || refresh.Off {
				continue
			}
		}
		reserve := accountUsageCadence
		if byDefault {
			reserve = accountUsageDefaultCadence
		}
		claimed := false
		err = accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error {
			for i := range f.Entries {
				q := &f.Entries[i]
				if q.ID == p.ID && q.Grant == p.Grant && !accountUsageDueAt(*q, inUse[q.ID]).After(at) {
					q.AttemptAt = &at
					q.NextAt = at.Add(reserve)
					claimed = true
				}
			}
			return nil
		})
		if err != nil || !claimed {
			continue
		}
		count++
		v, err := accountQuotaRefresh(batch, dir, p.ID, &s, run, env, now)
		failed := !accountUsageReadWorked(v, err)
		read := accounts.UsageRead{At: at, ID: p.ID, Default: byDefault, Outcome: accounts.UsageReadReported}
		if failed {
			read.Outcome, read.Reason = accounts.UsageReadFailed, accountUsageFailureReason(v, err)
		}
		noteAccountUsageRead(dir, read)
		retrying := byDefault && usageDefaultRetrying(refresh, p.ID, p.Grant)
		if byDefault && failed && (retrying || usageDefaultStops(p.Failures+1, read.Reason)) {
			_ = accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
				if f.DefaultGrant(p.ID, p.Grant) {
					f.Stopped = append(withoutStopped(f.Stopped, p.ID), accounts.UsageStopped{ID: p.ID, Grant: p.Grant, Reason: read.Reason, At: at})
				}
				return nil
			})
		} else if retrying && !failed {
			_ = accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
				if f.DefaultGrant(p.ID, p.Grant) && usageDefaultRetrying(*f, p.ID, p.Grant) {
					f.Stopped = withoutStopped(f.Stopped, p.ID)
				}
				return nil
			})
		}
		_ = accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error {
			for i := range f.Entries {
				q := &f.Entries[i]
				if q.ID != p.ID || q.Grant != p.Grant {
					continue
				}
				q.Failures = 0
				if failed {
					q.Failures = p.Failures + 1
					if q.Failures > 10 {
						q.Failures = 10
					}
				}
				delay := accountUsageCadence
				for n := 0; n < q.Failures && delay < time.Hour; n++ {
					delay *= 2
				}
				if delay > time.Hour {
					delay = time.Hour
				}
				if byDefault {
					delay = usageDefaultDelay(q.Failures, q.ID, at)
				}
				if failed && read.Reason == usageReadShellRoute {
					delay = accountUsageShellRouteAfter
				}
				if q.Failures == 0 && inUse[q.ID] {
					delay = usageInUseDelay(q.ID, at)
				}
				q.NextAt = now().UTC().Add(delay)
			}
			return nil
		})
	}
}

func accountUsageFailureReason(v accounts.QuotaView, err error) string {
	reason := v.Reason
	if v.FailedRefreshReason != "" {
		reason = v.FailedRefreshReason
	}
	switch {
	case reason != "" && accountUsageReasonSafe(reason):
		return reason
	case err != nil:
		return "read_unsaved"
	}
	return "status_unavailable"
}

func accountUsageReasonSafe(s string) bool {
	if len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z') && r != '_' {
			return false
		}
	}
	return true
}

func setAccountUsagePolling(dir, id string, enable bool, expected *accountQuotaSelection, env []string, now func() time.Time) error {
	var err error
	wasOff := false
	if enable {
		wasOff, err = clearAccountUsageOff(dir, id)
	} else {
		err = setAccountUsageOff(dir, id, true)
	}
	if err != nil {
		return err
	}
	refresh, err := accounts.LoadUsageRefresh(dir)
	if err == nil {
		err = usageSettingsRetry(func() error {
			return setAccountUsagePollingGrant(dir, id, enable, expected, env, now, refresh.DefaultGrant)
		})
	}
	if err != nil {
		if wasOff {
			_ = setAccountUsageOff(dir, id, true)
		}
		return err
	}
	if enable {
		_ = setAccountUsageOff(dir, id, false)
	}
	return nil
}

func setAccountUsagePollingGrant(dir, id string, enable bool, expected *accountQuotaSelection, env []string, now func() time.Time, isDefault func(id, grant string) bool) error {
	var s accountQuotaSelection
	var err error
	if enable {
		s, err = accountQuotaCapture(dir, id, env)
		if err != nil || !panelQuotaProviderSupported(s.Entry.Provider) || accountUsageStamp(s) == "" {
			return accounts.ErrChanged
		}
		if expected != nil && (!expected.same(s) || accountUsageStamp(*expected) != accountUsageStamp(s)) {
			return accounts.ErrChanged
		}
	}
	grant, err := panelRandom(16)
	if err != nil {
		return err
	}
	return accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error {
		if enable {
			for _, p := range f.Entries {
				if accountUsageMatches(p, s) && !isDefault(p.ID, p.Grant) {
					return nil
				}
			}
		}
		entries := f.Entries[:0]
		for _, p := range f.Entries {
			if p.ID != id {
				entries = append(entries, p)
			}
		}
		f.Entries = entries
		if enable {
			f.Entries = append(f.Entries, accounts.UsagePoll{ID: id, Revision: s.Entry.Revision, Binding: s.Bound, Executable: accountUsageStamp(s), Grant: grant, NextAt: now().UTC()})
		}
		return nil
	})
}
