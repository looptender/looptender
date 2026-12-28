package supervise

import (
	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/state"
)

func routeProvider(a config.Agent) string {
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

func (t *tick) loadProviderRestrictions() {
	if t.opts.ProviderRestrictionsDir == "" {
		return
	}
	t.loadAccountHolds()
	f, err := accounts.LoadProviderRestrictions(t.opts.ProviderRestrictionsDir)
	if err != nil {
		t.providerRestrictionsErr = err
		t.warn("provider-restrictions.json could not be read, so nothing is sent until it is fixed: %v", err)
		return
	}
	t.providerRestrictions = f
}

func (t *tick) providerRestricted(provider string) bool {
	if t.opts.ProviderRestrictionsDir == "" {
		return false
	}
	if t.providerRestrictionsErr != nil {
		return true
	}
	if provider == "" {
		return false
	}
	_, ok := accounts.ProviderRestrictionFor(t.providerRestrictions, provider)
	return ok
}

func (t *tick) loadAccountHolds() {
	f, err := accounts.LoadAccountHolds(t.opts.ProviderRestrictionsDir)
	if err != nil {
		t.accountHoldsErr = err
		t.warn("account-holds.json could not be read, so nothing is sent until it is fixed: %v", err)
		return
	}
	t.accountHolds = f
}

func (t *tick) accountHeld(a config.Agent) bool {
	if t.opts.ProviderRestrictionsDir == "" {
		return false
	}
	if t.accountHoldsErr != nil {
		return true
	}
	_, ok := t.accountHolds.Holds[a.Account]
	return ok
}

func (t *tick) routeHold(a config.Agent) string {
	switch {
	case t.providerRestricted(routeProvider(a)):
		return "provider restricted"
	case t.accountHeld(a):
		return "account held"
	}
	return ""
}

func (t *tick) recordRestriction(agent config.Agent, obs decide.Observation, acknowledged bool) {
	if decide.RestrictionScope(obs.ErrorClass, obs.Evidence, agent.Account != "") != decide.HoldAccount {
		t.recordProviderRestriction(agent, obs)
		return
	}
	if t.opts.DryRun || t.opts.ProviderRestrictionsDir == "" || obs.State != decide.Error || acknowledged {
		return
	}
	ev := evidence.Clean(obs.Evidence)
	if err := accounts.RecordAccountHold(t.opts.ProviderRestrictionsDir, accounts.AccountHold{
		Account:    agent.Account,
		Provider:   routeProvider(agent),
		RecordedAt: t.now,
		Loop:       t.loop.Name,
		Evidence:   &ev,
		SetBy:      accounts.HoldSetBySignal,
	}); err != nil {
		t.warn("the hold on the refused account could not be recorded, so other loops on it are not held yet: %v", err)
	}
}

func (t *tick) recordProviderRestriction(agent config.Agent, obs decide.Observation) {
	if t.opts.DryRun || t.opts.ProviderRestrictionsDir == "" {
		return
	}
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrRestricted {
		if obs.State != decide.Unknown {
			t.noteRestrictionRecorded(nil)
		}
		return
	}
	prov := routeProvider(agent)
	if prov == "" {
		return
	}
	turn := errorTurnKey(obs.ErrorTurn)
	if state.LoadRestrictionRecorded(t.loop.StateDir).SameTurn(t.res.Target, turn, t.st.LastSendAttemptAt) {
		return
	}
	var ev *evidence.Detail
	if obs.Evidence.Source != "" || obs.Evidence.Category != "" || obs.Evidence.Code != "" || obs.Evidence.HTTPStatus != nil || obs.Evidence.ExitCode != nil {
		cleaned := evidence.Clean(obs.Evidence)
		ev = &cleaned
	}
	if err := accounts.RecordProviderRestriction(t.opts.ProviderRestrictionsDir, accounts.ProviderRestriction{
		Provider:   prov,
		RecordedAt: t.now,
		Loop:       t.loop.Name,
		Evidence:   ev,
		Account:    agent.Account,
	}); err != nil {
		t.warn("provider restriction for %s could not be fully recorded: %v", prov, err)
		return
	}
	t.noteRestrictionRecorded(&state.RestrictionRecorded{Target: t.res.Target, Turn: turn, At: t.now})
}

func (t *tick) noteRestrictionRecorded(r *state.RestrictionRecorded) {
	if err := state.SaveRestrictionRecorded(t.loop.StateDir, r); err != nil {
		t.warn("which refused turn was recorded could not be saved, so a cleared restriction may be recorded again: %v", err)
	}
}

func (t *tick) filterRestrictedSummary(summary health.Summary) health.Summary {
	if t.opts.ProviderRestrictionsDir == "" || t.fb == nil {
		return summary
	}
	if t.providerRestrictionsErr == nil && t.accountHoldsErr == nil && len(t.providerRestrictions.Restrictions) == 0 && len(t.accountHolds.Holds) == 0 {
		return summary
	}
	filtered := health.Summary{
		Healthy:  []string{},
		Eligible: []string{},
		Min:      summary.Min,
		Span:     summary.Span,
	}
	for _, id := range summary.Eligible {
		c, ok := t.fb.Find(id)
		if !ok || t.routeHold(c.Agent) != "" {
			continue
		}
		filtered.Eligible = append(filtered.Eligible, id)
	}
	keys := map[string]bool{}
	for _, id := range summary.Healthy {
		c, ok := t.fb.Find(id)
		if !ok || t.routeHold(c.Agent) != "" {
			continue
		}
		filtered.Healthy = append(filtered.Healthy, id)
		switch t.fb.Redundancy.Span {
		case "provider":
			keys[c.Provider] = true
		case "group":
			keys[c.Group] = true
		default:
			keys[c.ID] = true
		}
	}
	filtered.Distinct = len(keys)
	filtered.Meets = filtered.Distinct >= filtered.Min && len(filtered.Healthy) > 0
	return filtered
}
