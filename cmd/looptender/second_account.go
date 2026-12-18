package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
)

const secondAccountPromptLabel = "Continue with a second subscription account of the same provider? (yes/no)"

type subscriptionAccountRef struct {
	RouteID    string
	Provider   string
	Account    string
	AccountDir string
	Billing    billing.Basis
}

type secondAccountFinding struct {
	Provider string
	Routes   []string
}

func normalizeAccountProvider(provider, adapter string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p != "" {
		return p
	}
	if spec, ok := runner.SpecFor(adapter); ok {
		return strings.ToLower(strings.TrimSpace(spec.Provider))
	}
	switch strings.ToLower(strings.TrimSpace(adapter)) {
	case "", "bb", "process", "sessionpipe":
		return ""
	default:
		return strings.ToLower(strings.TrimSpace(adapter))
	}
}

func cleanAccountDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return filepath.Clean(dir)
}

func agentAccountDir(a config.Agent) string {
	switch {
	case a.Claude != nil:
		return cleanAccountDir(a.Claude.Env["CLAUDE_CONFIG_DIR"])
	case a.Codex != nil:
		return cleanAccountDir(a.Codex.Env["CODEX_HOME"])
	case a.Cursor != nil:
		return cleanAccountDir(a.Cursor.Env["GROK_HOME"])
	}
	return ""
}

func billingForAgent(a config.Agent, entry *accounts.Entry) billing.Basis {
	if b := a.BillingBasis(); b != billing.Subscription {
		return b
	}
	if entry != nil {
		return billing.Of(entry.Billing)
	}
	return billing.Subscription
}

func accountRefFromAgent(routeID string, a config.Agent, entry *accounts.Entry) subscriptionAccountRef {
	account := strings.TrimSpace(a.Account)
	if account == "" && entry != nil {
		account = strings.TrimSpace(entry.ID)
	}
	dir := agentAccountDir(a)
	if dir == "" && entry != nil {
		dir = cleanAccountDir(setupAccountDir(entry, ""))
	}
	return subscriptionAccountRef{
		RouteID:    routeID,
		Provider:   normalizeAccountProvider(a.Provider, a.Adapter),
		Account:    account,
		AccountDir: dir,
		Billing:    billingForAgent(a, entry),
	}
}

func accountRefFromRoute(rt config.Route) subscriptionAccountRef {
	return subscriptionAccountRef{
		RouteID:    rt.ID,
		Provider:   normalizeAccountProvider(rt.Provider, ""),
		Account:    strings.TrimSpace(rt.Account),
		AccountDir: cleanAccountDir(rt.AccountDir),
		Billing:    billing.Of(rt.Billing),
	}
}

func twoDifferentSubscriptionAccounts(a, b subscriptionAccountRef) bool {
	if a.Provider == "" || a.Provider != b.Provider {
		return false
	}
	if a.Billing != billing.Subscription || b.Billing != billing.Subscription {
		return false
	}
	if a.Account != "" && b.Account != "" {
		return a.Account != b.Account
	}
	if a.AccountDir != "" && b.AccountDir != "" {
		return a.AccountDir != b.AccountDir
	}
	if (a.AccountDir != "") != (b.AccountDir != "") {
		return true
	}
	return false
}

func sameSubscriptionAccount(a, b subscriptionAccountRef) bool {
	if a.Provider == "" || a.Provider != b.Provider {
		return false
	}
	if a.Billing != billing.Subscription || b.Billing != billing.Subscription {
		return false
	}
	if a.Account != "" && b.Account != "" {
		return a.Account == b.Account
	}
	if a.AccountDir != "" && b.AccountDir != "" {
		return a.AccountDir == b.AccountDir
	}
	if a.Account == "" && b.Account == "" && a.AccountDir == "" && b.AccountDir == "" {
		return true
	}
	return false
}

func findSecondSubscriptionAccounts(refs []subscriptionAccountRef) []secondAccountFinding {
	byProvider := map[string][]subscriptionAccountRef{}
	for _, ref := range refs {
		if ref.Provider == "" || ref.Billing != billing.Subscription {
			continue
		}
		byProvider[ref.Provider] = append(byProvider[ref.Provider], ref)
	}
	providers := make([]string, 0, len(byProvider))
	for p := range byProvider {
		providers = append(providers, p)
	}
	sort.Strings(providers)
	var findings []secondAccountFinding
	for _, p := range providers {
		group := byProvider[p]
		if len(group) < 2 {
			continue
		}
		distinct := false
		for i := 0; i < len(group) && !distinct; i++ {
			for j := i + 1; j < len(group); j++ {
				if twoDifferentSubscriptionAccounts(group[i], group[j]) {
					distinct = true
					break
				}
			}
		}
		if !distinct {
			continue
		}
		seen := map[string]bool{}
		var routes []string
		for _, ref := range group {
			if ref.RouteID == "" || seen[ref.RouteID] {
				continue
			}
			seen[ref.RouteID] = true
			routes = append(routes, ref.RouteID)
		}
		findings = append(findings, secondAccountFinding{Provider: p, Routes: routes})
	}
	return findings
}

func addingSecondSubscriptionAccount(existing []subscriptionAccountRef, added subscriptionAccountRef) (secondAccountFinding, bool) {
	if added.Provider == "" || added.Billing != billing.Subscription {
		return secondAccountFinding{}, false
	}
	for _, ex := range existing {
		if sameSubscriptionAccount(ex, added) {
			return secondAccountFinding{}, false
		}
	}
	var matched []string
	seen := map[string]bool{}
	for _, ex := range existing {
		if !twoDifferentSubscriptionAccounts(ex, added) {
			continue
		}
		if ex.RouteID != "" && !seen[ex.RouteID] {
			seen[ex.RouteID] = true
			matched = append(matched, ex.RouteID)
		}
	}
	if len(matched) == 0 {
		return secondAccountFinding{}, false
	}
	if added.RouteID != "" && !seen[added.RouteID] {
		matched = append(matched, added.RouteID)
	}
	return secondAccountFinding{Provider: added.Provider, Routes: matched}, true
}

func loopSubscriptionAccountRefs(cfg *config.Config, primaryEntry *accounts.Entry, fallbackEntries map[int]*accounts.Entry) []subscriptionAccountRef {
	if cfg == nil {
		return nil
	}
	refs := []subscriptionAccountRef{accountRefFromAgent("primary", cfg.Loop.Agent, primaryEntry)}
	if fb := currentRoutes(cfg); fb != nil {
		for i, c := range fb.Candidates {
			if c.Disabled {
				continue
			}
			var entry *accounts.Entry
			if fallbackEntries != nil {
				entry = fallbackEntries[i]
			}
			refs = append(refs, accountRefFromAgent(c.ID, c.Agent, entry))
		}
	}
	return refs
}

func initSecondSubscriptionAccounts(cfg *config.Config, o initOptions) []secondAccountFinding {
	fallbackEntries := map[int]*accounts.Entry{}
	for i, fb := range o.fallbacks {
		if fb.accountEntry != nil {
			fallbackEntries[i] = fb.accountEntry
		}
	}
	return findSecondSubscriptionAccounts(loopSubscriptionAccountRefs(cfg, o.accountEntry, fallbackEntries))
}

func fallbackAddSecondSubscriptionAccount(cfg *config.Config, plan *fallbackAddPlan) (secondAccountFinding, bool) {
	existing := loopSubscriptionAccountRefs(cfg, nil, nil)
	added := accountRefFromAgent(plan.candidate.ID, plan.candidate.Agent, plan.accountEntry)
	return addingSecondSubscriptionAccount(existing, added)
}

func routeAddSecondSubscriptionAccount(existing []config.Route, added config.Route) (secondAccountFinding, bool) {
	refs := make([]subscriptionAccountRef, 0, len(existing))
	for _, rt := range existing {
		if rt.Disabled {
			continue
		}
		refs = append(refs, accountRefFromRoute(rt))
	}
	return addingSecondSubscriptionAccount(refs, accountRefFromRoute(added))
}

func secondAccountSummary(findings []secondAccountFinding) string {
	if len(findings) == 1 {
		f := findings[0]
		if len(f.Routes) > 0 {
			return fmt.Sprintf("more than one %s subscription account (%s)", f.Provider, strings.Join(f.Routes, ", "))
		}
		return fmt.Sprintf("more than one %s subscription account", f.Provider)
	}
	parts := make([]string, 0, len(findings))
	for _, f := range findings {
		if len(f.Routes) > 0 {
			parts = append(parts, fmt.Sprintf("%s (%s)", f.Provider, strings.Join(f.Routes, ", ")))
		} else {
			parts = append(parts, f.Provider)
		}
	}
	return "more than one subscription account for: " + strings.Join(parts, "; ")
}

func secondAccountWarningText(findings []secondAccountFinding) string {
	return "This configuration uses " + secondAccountSummary(findings) + ". Using multiple subscription accounts of the same provider may conflict with the provider's terms; a metered API route or another provider avoids that risk."
}

func secondAccountRefusalText(findings []secondAccountFinding) string {
	return secondAccountWarningText(findings) + " Pass --confirm-second-account to confirm this configuration."
}

func doctorSecondAccounts(r *doctorReport, cfg *config.Config) {
	loopFindings := findSecondSubscriptionAccounts(loopSubscriptionAccountRefs(cfg, nil, nil))
	var standardFindings []secondAccountFinding
	if path, err := config.StandardRoutesPath(); err == nil {
		if raw, err := config.ReadRoutesFile(path); err == nil {
			if parsed, err := config.ParseRoutes(raw); err == nil {
				refs := make([]subscriptionAccountRef, 0, len(parsed.Routes))
				for _, rt := range parsed.Routes {
					if rt.Disabled {
						continue
					}
					refs = append(refs, accountRefFromRoute(rt))
				}
				standardFindings = findSecondSubscriptionAccounts(refs)
			}
		}
	}
	if len(loopFindings) == 0 && len(standardFindings) == 0 {
		return
	}
	fix := "Use a different provider or a metered API route (billing: metered) as the fallback if you want to avoid multiple subscriptions of the same provider (docs/accounts.md)."
	switch {
	case len(loopFindings) > 0 && len(standardFindings) > 0 && !cfg.Loop.FollowsStandard():
		r.add("routes.second_account", "warning",
			"This loop configures "+secondAccountSummary(loopFindings)+", and the standard route list configures "+secondAccountSummary(standardFindings)+". Using multiple subscription accounts of the same provider may conflict with the provider's terms.",
			fix)
	case len(loopFindings) > 0:
		r.add("routes.second_account", "warning",
			"This loop configures "+secondAccountSummary(loopFindings)+". Using multiple subscription accounts of the same provider may conflict with the provider's terms.",
			fix)
	default:
		r.add("routes.second_account", "warning",
			"The standard route list configures "+secondAccountSummary(standardFindings)+". Using multiple subscription accounts of the same provider may conflict with the provider's terms.",
			fix)
	}
}
