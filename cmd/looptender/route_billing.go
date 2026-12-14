package main

import (
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
)

type routeBillingResult struct {
	ID string
	config.AccountBilling
}

func routeBillingChecks(cfg *config.Config) []routeBillingResult {
	var out []routeBillingResult
	check := func(id string, a config.Agent) {
		if r, ok := config.CheckAccountBilling(a); ok {
			out = append(out, routeBillingResult{ID: id, AccountBilling: r})
		}
	}
	check("primary", cfg.Loop.Agent)
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			check(c.ID, c.Agent)
		}
	}
	return out
}

func billingLeftOut(cfg *config.Config) []config.RouteSkip {
	var out []config.RouteSkip
	for _, s := range cfg.RouteList.Skipped {
		if strings.HasPrefix(s.Reason, config.BillingMismatch+":") || s.Reason == config.MeteredOwnBudget || (s.Reason == config.MeteredNotAllowed && cfg.RouteList.Source != config.RoutesStandard) {
			out = append(out, s)
		}
	}
	return out
}

func credentialLikeEnv(cfg *config.Config) []string {
	out := config.CredentialLikeEnv(cfg.Loop, "loop.")
	if fb := cfg.FallbackSet; fb != nil && cfg.RouteList.Source != config.RoutesStandard {
		for i, c := range fb.Candidates {
			out = append(out, config.CredentialLikeEnv(c, fmt.Sprintf("candidates[%d].", i))...)
		}
	}
	return out
}

func validateRouteBilling(e env, cfg *config.Config) bool {
	ok := true
	for _, r := range routeBillingChecks(cfg) {
		switch {
		case r.Unreadable && r.Declared.API():
			ok = false
			e.errf("error: route %s: billing: the account directory's settings.json could not be read, so its declared billing %s cannot be confirmed", r.ID, r.Declared)
		case r.Unreadable:
			e.errf("warning: route %s: billing: the account directory's settings.json could not be read, so its billing was not compared; it is used as declared, %s", r.ID, r.Declared)
		case r.Refused():
			ok = false
			e.errf("error: route %s: billing%s: %s; only names and the base URL's host were read", r.ID, billingHostText(r.Check.Derived.Host), r.Check.Problem)
		case r.Declared.API() && r.Check.Derived.Basis == r.Declared:
			fmt.Fprintf(e.stdout, "billing (%s): %s%s, matching its account directory\n", r.ID, r.Declared, billingHostText(r.Check.Derived.Host))
		case r.Declared.API():
			fmt.Fprintf(e.stdout, "billing (%s): %s as declared; its account directory alone reads as %s%s\n", r.ID, r.Declared, r.Check.Derived.Basis, billingHostText(r.Check.Derived.Host))
		}
	}
	for _, s := range billingLeftOut(cfg) {
		ok = false
		e.errf("error: route %s is left out of this loop's order: %s; only names and the base URL's host were read", s.ID, strings.TrimPrefix(s.Reason, config.BillingMismatch+": "))
	}
	for _, name := range credentialLikeEnv(cfg) {
		e.errf("warning: %s looks like a credential; keep keys out of Looptender's files (docs/api-routes.md#the-key). Only the name is shown.", name)
	}
	return ok
}

func billingHostText(host string) string {
	if host == "" {
		return ""
	}
	return " via " + host
}

type firstRouteBilling struct {
	Reason string `json:"reason"`
	Probed bool   `json:"probed"`
}

func firstRouteBillingOf(cfg *config.Config) *firstRouteBilling {
	b, ok := config.CheckAccountBilling(cfg.Loop.Agent)
	if !ok || !b.Refused() {
		return nil
	}
	return &firstRouteBilling{Reason: config.BillingMismatch + ": " + b.Check.Problem, Probed: b.Check.Derived.Basis != billing.Metered}
}
