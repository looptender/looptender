package main

import (
	"slices"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

const (
	studioSwitchStudio  = "studio"
	studioSwitchCLIOnly = "cli_only"
	studioSwitchNone    = "none"
)

type studioDefaultRoute struct {
	Rank         int    `json:"rank"`
	Account      string `json:"account,omitempty"`
	Provider     string `json:"provider"`
	ProviderName string `json:"providerName"`
	Model        string `json:"model"`
	Effort       string `json:"effort,omitempty"`
	Enter        string `json:"enter"`
	Off          bool   `json:"off,omitempty"`
}

func studioProviderSwitch(provider string) string {
	return studioProviderSwitchOn(provider, routerSwitchingBuilt)
}

func studioProviderSwitchOn(provider string, built bool) string {
	if !built {
		return studioSwitchNone
	}
	switch studioCanonicalProvider(provider) {
	case "claude-code":
		return studioSwitchStudio
	case "codex":
		return studioSwitchCLIOnly
	}
	return studioSwitchNone
}

func studioDefaultRoutesOf(f accounts.File, accountsDir string) ([]studioDefaultRoute, bool) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil, false
	}
	std, err := config.LoadRoutes(path)
	if err != nil || std == nil {
		return nil, false
	}
	out := make([]studioDefaultRoute, 0, len(std.Routes))
	for i, rt := range std.Routes {
		entry := studioDefaultRoute{
			Rank:         i + 1,
			Provider:     studioCanonicalProvider(rt.Provider),
			ProviderName: studioProviderName(rt.Provider),
			Model:        rt.Model,
			Effort:       rt.Effort,
			Enter:        rt.Enter,
			Off:          rt.Disabled,
		}
		if rt.Account != "" {
			entry.Account = f.Handle(rt.Account)
		}
		out = append(out, entry)
	}
	return out, studioDefaultRoutesDiffer(std.Routes, accountsDir)
}

func studioDefaultRoutesDiffer(routes []config.Route, accountsDir string) bool {
	if len(routes) == 0 {
		return false
	}
	dir, err := accountsDirectory(accountsDir)
	if err != nil {
		return false
	}
	routing, err := accounts.LoadRouting(dir)
	if err != nil || !routing.DefaultRouteOrder {
		return false
	}
	cat, err := accounts.Load(dir)
	if err != nil {
		return false
	}
	saved, _ := accounts.LoadOrder(dir)
	written := make([]string, len(routes))
	for i, rt := range routes {
		written[i] = rt.ID
	}
	return !slices.Equal(written, accounts.ProjectRouteOrder(accounts.Ordered(cat, saved), routes))
}
