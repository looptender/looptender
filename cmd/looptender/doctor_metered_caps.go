package main

import (
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
)

const doctorMeteredProviderCapID = "routes.metered_provider_cap"

const doctorMeteredProviderCapFix = "Set a hard spend cap (such as a per-key or workspace budget limit) directly with each metered provider (docs/api-routes.md#set-a-provider-side-spend-cap)."

func configuredMeteredRouteIDs(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if cfg.Loop.Agent.BillingBasis() == billing.Metered {
		add("primary")
	}
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			if c.Disabled {
				continue
			}
			if c.BillingBasis() == billing.Metered {
				add(c.ID)
			}
		}
	}
	for _, s := range cfg.RouteList.Skipped {
		if s.Reason == config.MeteredNotAllowed || s.Reason == config.MeteredOwnBudget {
			add(s.ID)
		}
	}
	if cfg.Loop.FollowsStandard() {
		if path, err := config.StandardRoutesPath(); err == nil {
			if raw, err := config.ReadRoutesFile(path); err == nil {
				if parsed, err := config.ParseRoutes(raw); err == nil {
					for _, rt := range parsed.Routes {
						if rt.Disabled {
							continue
						}
						if billing.Of(rt.Billing) == billing.Metered {
							add(rt.ID)
						}
					}
				}
			}
		}
	}
	return ids
}

func doctorMeteredProviderCap(r *doctorReport, cfg *config.Config) {
	ids := configuredMeteredRouteIDs(cfg)
	if len(ids) == 0 {
		return
	}
	noun := "metered routes are"
	if len(ids) == 1 {
		noun = "metered route is"
	}
	r.add(
		doctorMeteredProviderCapID,
		"warning",
		fmt.Sprintf("%d %s configured (%s). Looptender's daily ceilings are local estimates and cannot stop a provider bill mid-turn or across other tools.", len(ids), noun, strings.Join(ids, ", ")),
		doctorMeteredProviderCapFix,
	)
}
