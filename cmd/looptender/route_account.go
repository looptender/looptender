package main

import (
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

func routeAccountCatalog(dir string) *accounts.File {
	path, err := accountsDirectory(dir)
	if err != nil {
		return nil
	}
	f, err := accounts.Load(path)
	if err != nil {
		return nil
	}
	return &f
}

func routeAccountsNamed(cfg *config.Config) bool {
	if cfg.Loop.Account != "" {
		return true
	}
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			if c.Account != "" {
				return true
			}
		}
	}
	return false
}

func routeAccountOf(a config.Agent, catalogDir string) *accounts.RouteAccount {
	var f *accounts.File
	if a.Account != "" {
		f = routeAccountCatalog(catalogDir)
	}
	r := accounts.CheckRoute(f, a)
	return &r
}

func routeAccountChecks(cfg *config.Config, catalogDir string) (results []routeAccountResult, readable bool) {
	if !routeAccountsNamed(cfg) {
		return nil, true
	}
	f := routeAccountCatalog(catalogDir)
	check := func(id string, a config.Agent) {
		if a.Account != "" {
			results = append(results, routeAccountResult{ID: id, RouteAccount: accounts.CheckRoute(f, a)})
		}
	}
	check("primary", cfg.Loop.Agent)
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			check(c.ID, c.Agent)
		}
	}
	return results, f != nil
}

type routeAccountResult struct {
	ID string
	accounts.RouteAccount
}

func dockCatalogAccount(in *dockChainInput, a config.Agent) *accounts.RouteAccount {
	r := accounts.CheckRoute(in.Catalog, a)
	return &r
}

func dockLinkAccountRoutes(v *accounts.View, r dockReport) {
	named := map[string]bool{}
	complete := r.Complete && r.Registry.Availability == "available" && r.Registry.Omitted == 0
	for _, l := range r.Loops {
		if l.Chain.Availability == "unknown" || l.Chain.Omitted > 0 {
			complete = false
		}
		for _, e := range l.Chain.Entries {
			if a := e.CatalogAccount; a != nil && a.Assigned == "by_you" && a.Account != "" {
				named[a.Account] = true
			}
		}
	}
	accounts.LinkRoutes(v, named, complete)
}

func dockObservedAccount(in *dockChainInput, a config.Agent, stated *accounts.RouteAccount, now time.Time) *observedAccount {
	if !observedProvider(a) {
		return nil
	}
	o := observeRouteAccount(a.Provider, in.RouteAccount, in.RouteAccountErr, in.Catalog, in.Logins, now)
	if stated != nil && stated.Assigned == "by_you" {
		if o = o.againstConfigured(stated.Account, in.Catalog, in.Logins); !o.Differs {
			return nil
		}
	}
	return o
}
