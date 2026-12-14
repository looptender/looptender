package main

import (
	"github.com/looptender/looptender/internal/accounts"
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
	switch studioCanonicalProvider(provider) {
	case "claude-code":
		return studioSwitchStudio
	case "codex":
		return studioSwitchCLIOnly
	}
	return studioSwitchNone
}

func studioDefaultRoutesOf(f accounts.File, accountsDir string) []studioDefaultRoute {
	std, err := studioWorkLoadStandardRoutes(accountsDir)
	if err != nil || std == nil {
		return nil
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
	return out
}
