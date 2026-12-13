package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
)

type routeBillingResult struct {
	ID         string
	Declared   billing.Basis
	Derived    billing.Derived
	Problem    string
	Unreadable bool
	Refused    bool
}

func routeBillingChecks(cfg *config.Config) []routeBillingResult {
	var out []routeBillingResult
	check := func(id string, a config.Agent) {
		if r, ok := routeBillingCheck(id, a); ok {
			out = append(out, r)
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

func routeBillingCheck(id string, a config.Agent) (routeBillingResult, bool) {
	if a.Claude == nil {
		return routeBillingResult{}, false
	}
	dir := a.Claude.Env["CLAUDE_CONFIG_DIR"]
	if dir == "" {
		return routeBillingResult{}, false
	}
	r := routeBillingResult{ID: id, Declared: a.BillingBasis()}
	s, err := readAccountSettings(dir)
	if err != nil {
		r.Unreadable, r.Refused = true, r.Declared.API()
		r.Problem = "the account directory's settings.json could not be read, so its billing was not compared"
		return r, true
	}
	c := billing.CrossCheck(r.Declared, s, a.Claude.Env[billing.BaseURLName])
	r.Derived, r.Problem, r.Refused = c.Derived, c.Problem, c.Refused()
	return r, true
}

func readAccountSettings(dir string) (billing.ClaudeSettings, error) {
	f, err := os.Open(filepath.Join(dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return billing.ClaudeSettings{}, nil
	}
	if err != nil {
		return billing.ClaudeSettings{}, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return billing.ClaudeSettings{}, errors.New("not a regular file")
	}
	return billing.ReadClaudeSettings(f)
}

func validateRouteBilling(e env, cfg *config.Config) bool {
	ok := true
	for _, r := range routeBillingChecks(cfg) {
		switch {
		case r.Refused:
			ok = false
			e.errf("error: route %s: billing: %s; only names and the base URL's host were read", r.ID, r.Problem)
		case r.Unreadable:
			e.errf("warning: route %s: billing: %s; it is treated as declared, %s", r.ID, r.Problem, r.Declared)
		case r.Declared.API():
			fmt.Fprintf(e.stdout, "billing (%s): %s%s, matching its account directory\n", r.ID, r.Declared, billingHostText(r.Derived.Host))
		}
	}
	return ok
}

func billingHostText(host string) string {
	if host == "" {
		return ""
	}
	return " via " + host
}
