package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
)

func tickUsageReadsOff(account string) bool {
	dir, err := accountsDirectory(usageWatchAccountsDir)
	if err != nil {
		return true
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return false
	}
	f, err := accounts.LoadUsageRefresh(dir)
	return err != nil || f.Off || account != "" && f.AccountOff(account)
}

func tickRouteUsage(ctx context.Context, agent config.Agent, model string) ([]decide.UsageWindow, error) {
	if agent.Account != "" {
		v, err := tickUsageRead(ctx, agent.Account)
		switch {
		case err != nil:
			return nil, err
		case v.State != "reported" || v.Freshness == "stale" || v.Details == nil:
			if v.Reason != "" {
				return nil, errors.New(v.Reason)
			}
			return nil, errors.New("usage_unavailable")
		}
		return usageWindowsOf(v.Details, model), nil
	}
	details, reason := agentUsage(ctx, agent, usageWatchQuotaRead)
	if reason != "" {
		return nil, errors.New(reason)
	}
	return usageWindowsOf(details, model), nil
}

func agentUsage(ctx context.Context, agent config.Agent, read accountQuotaRun) (*accounts.QuotaDetails, string) {
	provider, cli := "", ""
	switch {
	case agent.Adapter == "claude" && agent.Claude != nil:
		provider, cli = "claude-code", agent.Claude.CLI
		if cli == "" {
			cli = "claude"
		}
	case agent.Adapter == "codex" && agent.Codex != nil:
		provider, cli = "codex", agent.Codex.CLI
		if cli == "" {
			cli = "codex"
		}
	case agent.Adapter == "antigravity" && agent.Antigravity != nil:
		provider, cli = "antigravity", agent.Antigravity.CLI
	case agent.Adapter == "cursor" && agent.Cursor != nil:
		provider, cli = "cursor", agent.Cursor.CLI
	default:
		return nil, "unsupported_provider"
	}
	if cli == "" {
		return nil, "program_missing"
	}
	c := config.Candidate{Agent: agent}
	env := envvar.WithoutSupervisorSession(os.Environ())
	if provider == "claude-code" {
		billing := runner.ClaudeInheritedBilling()
		env = slices.DeleteFunc(os.Environ(), func(pair string) bool {
			name, _, _ := strings.Cut(pair, "=")
			return slices.Contains(billing, name)
		})
	}
	set := c.ProbeEnv()
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		env = append(env, name+"="+set[name])
	}
	raw, err := read(ctx, provider, cli, env, c.ProbeWorkdir())
	switch provider {
	case "claude-code":
		return accountClaudeQuotaParse(raw, err)
	case "antigravity":
		return accountAntigravityQuotaParse(raw, err)
	case "cursor":
		return accountGrokQuotaParse(raw, err)
	}
	return accountQuotaDetailsParse(raw, err)
}

func usageWindowsOf(d *accounts.QuotaDetails, model string) []decide.UsageWindow {
	var out []decide.UsageWindow
	if d == nil {
		return out
	}
	for _, b := range d.Buckets {
		applies, all := decide.WindowCovers(b.Key, model)
		if family := antigravityBucketFamily(b.Key); family != "" {
			applies, all = family == antigravityModelFamily(model), false
		}
		if !applies {
			continue
		}
		for _, w := range b.Windows {
			if w.ResetsAt == nil {
				continue
			}
			name := b.Key
			if len(b.Windows) > 1 {
				name += " " + w.Name
			}
			out = append(out, decide.UsageWindow{Name: name, AllModels: all, UsedPercent: w.UsedPercent, ResetsAt: *w.ResetsAt})
		}
	}
	return out
}
