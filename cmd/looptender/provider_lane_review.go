package main

import (
	"fmt"
	"slices"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func hasProviderRule(list []config.Candidate) bool {
	return slices.ContainsFunc(list, func(c config.Candidate) bool { return c.Lanes == config.LanesNewProvider })
}

func providerLaneReview(l config.Loop, c config.Candidate, account string) string {
	caps := "Lanes must be enabled first. Their running and daily caps apply."
	if l.StateDir != "" {
		if f, exists, err := nativelane.Load(l.StateDir); err == nil && exists && f.Enabled {
			caps = fmt.Sprintf("The caps are %d running and %d starts per day.", f.MaxActive, f.MaxPerDay)
		}
	}
	return providerLaneTerms(c, account, caps)
}

func providerLaneTerms(c config.Candidate, account, caps string) string {
	source := "Claude Code"
	if c.Adapter == "claude" {
		source = "Codex"
	}
	if account == "" {
		account = c.Account
		if account == "" {
			account = "the usual account"
		}
	}
	if _, folder := accounts.RouteSelection(c.Agent); folder != "" {
		account += fmt.Sprintf(" (login folder %q)", folder)
	}
	permission := limitsPermissionSaid[limitsPermissionWord(c.Agent)]
	if permission == "" {
		permission = "unknown, so the lane holds"
	}
	text := fmt.Sprintf("You approve a rule for future %s lanes. It applies without asking about each task. At a usage limit a new %s session on %s would get the original task and read the unfinished work in the lane's worktree. It gets no transcript. The step uses %s at %s effort. Permission is the lower of the lane's and the step's (%s). If they cannot be compared, the lane holds. Looptender adds no writable folders beyond the lane's worktree and handoff folder.", source, studioProviderName(c.Provider), account, c.Model(), c.Effort(), permission)
	if c.Adapter == "codex" {
		text += " Codex can also write temporary folders."
	}
	text += " The account's own tools, network and folder settings still apply. " + caps + " Each move uses a slot and a daily start. At most five moves per check, each step once per lane."
	if c.Disabled {
		text += " This step is off."
	}
	return text + " This build records the rule but cannot start the new session."
}
