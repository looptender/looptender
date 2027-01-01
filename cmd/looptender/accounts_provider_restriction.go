package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
)

var providerRestrictionsAccountsDir string

func providerRestrictionsDir() string {
	dir, err := accountsDirectory(providerRestrictionsAccountsDir)
	if err != nil {
		return ""
	}
	return dir
}

type providerRestrictionClearOut struct {
	SchemaVersion int        `json:"schemaVersion"`
	Outcome       string     `json:"outcome"`
	Provider      string     `json:"provider"`
	RecordedAt    *time.Time `json:"recordedAt,omitempty"`
}

func accountsClearRestrictionCommand(e env, path, provider string, asJSON bool) int {
	prov := accounts.CanonicalProvider(provider)
	if prov == "" {
		e.errf("accounts clear-restriction: --provider is required (for example claude-code, codex, antigravity, or cursor)")
		return exitUsage
	}
	if fromAgentSession() {
		e.errf("accounts clear-restriction: only a person from an ordinary terminal outside BB and supervised sessions may clear a provider restriction; nothing changed")
		return exitFailed
	}
	removed, cleared, err := accounts.ClearProviderRestriction(path, prov)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("accounts clear-restriction: operation already running")
			return exitSkipped
		}
		e.errf("accounts clear-restriction: provider-restrictions.json could not be read or updated; nothing changed")
		return exitFailed
	}
	out := providerRestrictionClearOut{SchemaVersion: 1, Outcome: "none", Provider: prov}
	if cleared {
		at := removed.RecordedAt.UTC()
		out.Outcome = "cleared"
		out.RecordedAt = &at
	}
	if asJSON {
		raw, _ := json.Marshal(out)
		e.stdout.Write(append(raw, '\n'))
		return exitOK
	}
	if cleared {
		fmt.Fprintf(e.stdout, "Cleared the provider-wide restriction for %s (recorded %s). Resume held loops with looptender resume.\n", prov, removed.RecordedAt.UTC().Format(time.RFC3339))
	} else {
		fmt.Fprintf(e.stdout, "No provider-wide restriction is recorded for %s; nothing changed.\n", prov)
	}
	return exitOK
}

type providerRestrictionStatus struct {
	Provider     string           `json:"provider,omitempty"`
	Active       bool             `json:"active"`
	RecordedAt   *time.Time       `json:"recordedAt,omitempty"`
	Loop         string           `json:"loop,omitempty"`
	Account      string           `json:"account,omitempty"`
	AccountLabel string           `json:"accountLabel,omitempty"`
	Several      bool             `json:"severalAccounts,omitempty"`
	Evidence     *evidence.Detail `json:"evidence,omitempty"`
	Unreadable   bool             `json:"unreadable,omitempty"`
	Error        string           `json:"error,omitempty"`
}

func shownAccount(id, label string) string {
	if label != "" {
		return label
	}
	return id
}

func accountLabelIn(dir, id string) string {
	if id == "" {
		return ""
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return ""
	}
	if e := accounts.Find(&f, id); e != nil {
		return e.Label
	}
	return ""
}

func (r providerRestrictionStatus) onAccount() string {
	if r.Account == "" {
		return ""
	}
	if r.Several {
		return ", refused on account " + shownAccount(r.Account, r.AccountLabel) + " and at least one other route"
	}
	return ", refused on account " + shownAccount(r.Account, r.AccountLabel)
}

func (r providerRestrictionStatus) narrowHint() string {
	var d evidence.Detail
	if r.Evidence != nil {
		d = *r.Evidence
	}
	if decide.NarrowRestriction(d, r.Account != "", r.Several) != decide.NarrowAllowed {
		return ""
	}
	return ", or review holding only this account with looptender accounts narrow-restriction --provider " + r.Provider
}

func agentCanonicalProvider(a config.Agent) string {
	if p := accounts.CanonicalProvider(a.Provider); p != "" {
		return p
	}
	switch a.Adapter {
	case "claude":
		return "claude-code"
	case "codex", "cursor", "antigravity", "acp", config.SessionpipeAdapter:
		return accounts.CanonicalProvider(a.Adapter)
	}
	return ""
}

func describeProviderRestriction(a config.Agent) *providerRestrictionStatus {
	dir := providerRestrictionsDir()
	if dir == "" {
		return nil
	}
	f, err := accounts.LoadProviderRestrictions(dir)
	if err != nil {
		return &providerRestrictionStatus{
			Unreadable: true,
			Error:      "provider-restrictions.json could not be read; checks hold until it is fixed",
		}
	}
	prov := agentCanonicalProvider(a)
	if prov == "" {
		return nil
	}
	r, ok := accounts.ProviderRestrictionFor(f, prov)
	if !ok {
		return nil
	}
	at := r.RecordedAt.UTC()
	return &providerRestrictionStatus{
		Provider:     r.Provider,
		Active:       true,
		RecordedAt:   &at,
		Loop:         r.Loop,
		Account:      r.Account,
		AccountLabel: accountLabelIn(dir, r.Account),
		Several:      r.Several,
		Evidence:     r.Evidence,
	}
}
