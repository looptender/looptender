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

type providerLaneRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func providerLaneReview(l config.Loop, c config.Candidate, account string) limitPlanStepLanes {
	caps := "set when you enable lanes"
	if l.StateDir != "" {
		if f, exists, err := nativelane.Load(l.StateDir); err == nil && exists && f.Enabled {
			caps = providerLaneCaps(f.MaxActive, f.MaxPerDay)
		}
	}
	review := providerLaneTerms(c, account, caps)
	if !slices.Contains(l.Errors.FailoverOn, "rate_limit") {
		review.What = "stay"
		review.Notice = "Off because errors.failover_on omits rate_limit."
	}
	return review
}

func providerLaneCaps(active, daily int) string {
	return fmt.Sprintf("%d running, %d a day", active, daily)
}

func providerLaneAccount(c config.Candidate, account string) string {
	if account == "" {
		account = c.Account
		if account == "" {
			account = "its usual account"
		}
	}
	if _, folder := accounts.RouteSelection(c.Agent); folder != "" {
		account += fmt.Sprintf(" (login folder %q)", folder)
	}
	return account
}

func providerLaneLead(c config.Candidate, detail string) string {
	lead := fmt.Sprintf("At a limit, future lanes go on in a new %s session%s, without asking you each time.", studioProviderName(c.Provider), detail)
	if c.Disabled {
		return "Step off. " + lead
	}
	return lead
}

func providerLaneTerms(c config.Candidate, account, caps string) limitPlanStepLanes {
	word := limitsPermissionWord(c.Agent)
	permission := "the lower of the lane's and this step's (" + limitsPermissionSaid[word] + ")"
	if limitsPermissionSaid[word] == "" {
		permission = "unknown, so the lane holds"
	}
	folders := "the lane's worktree and handoff folder"
	if c.Adapter == "codex" {
		folders += ", plus temporary folders"
		if _, ok := config.HeadlessPermissionMode(c.Adapter, config.LowerPermission(limitsPermissionAuto, word)); !ok {
			permission += ". Claude lanes on auto hold because Codex has no auto setting."
		}
	}
	what := "new-provider"
	if c.Disabled {
		what = "stay"
	}
	return limitPlanStepLanes{
		What: what,
		Text: providerLaneLead(c, ""),
		Rows: []providerLaneRow{
			{"Account", account},
			{"Model and effort", c.Model() + " at " + c.Effort() + " effort"},
			{"Gets", "the original task and the lane's unfinished work, no transcript"},
			{"Permission", permission},
			{"Can write", folders},
			{"Also applies", "that account's own tools, network and folders"},
			{"Limits", caps},
		},
	}
}

func (s limitPlanStepLanes) lines() []string {
	lines := []string{s.Text}
	for _, row := range s.Rows {
		lines = append(lines, fmt.Sprintf("%-18s%s", row.Label, row.Value))
	}
	if s.Notice != "" {
		lines = append(lines, s.Notice)
	}
	return lines
}
