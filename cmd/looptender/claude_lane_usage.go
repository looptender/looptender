package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/supervise"
)

type claudeLaneReader struct {
	dir       string
	supported bool
	read      func(context.Context, string, []string, string) ([]byte, error)
}

func (r claudeLaneReader) selection(dir string, a config.Agent) (accountQuotaSelection, string) {
	var none accountQuotaSelection
	if a.Adapter != "claude" || a.Claude == nil || !config.ValidAccountID(a.Account) || a.BillingBasis().API() {
		return none, ""
	}
	cli := a.Claude.CLI
	if !filepath.IsAbs(cli) {
		if filepath.Base(cli) != cli {
			return none, ""
		}
		path, ok := a.Claude.Env["PATH"]
		if !ok {
			path = os.Getenv("PATH")
		}
		var err error
		cli, err = runner.FindProgram(cli, path)
		if err != nil || cli == "" {
			return none, ""
		}
	}
	env := os.Environ()
	s, err := accountQuotaCapture(dir, a.Account, env)
	if err != nil || s.Entry.Provider != "claude-code" || s.Entry.CLI != cli || s.Entry.BillingBasis() != a.BillingBasis() {
		return none, ""
	}
	mode, folder := accounts.RouteSelection(a)
	if mode != s.Entry.Mode || folder != s.Entry.Directory || nativelane.HasMoveEndpoint(a) {
		return none, ""
	}
	if home, ok := a.Claude.Env["HOME"]; ok && home != os.Getenv("HOME") {
		return none, ""
	}
	if mode == "inherited" && os.Getenv("CLAUDE_CONFIG_DIR") != "" {
		return none, ""
	}
	for key := range a.Claude.Env {
		if accounts.LoginSelector("claude-code", []string{key}) != "" {
			return none, ""
		}
	}
	for _, key := range accounts.LoginSelectors("claude-code", accounts.EnvironmentNames(env)) {
		if os.Getenv(key) != "" {
			return none, ""
		}
	}
	polls, err := accounts.LoadUsagePolling(dir)
	if err != nil {
		return none, ""
	}
	refresh, err := accounts.LoadUsageRefresh(dir)
	if err != nil || refresh.AccountOff(a.Account) {
		return none, ""
	}
	for _, p := range polls.Entries {
		if p.ID != a.Account || !accountUsageMatches(p, s) {
			continue
		}
		if refresh.DefaultGrant(p.ID, p.Grant) {
			if _, stopped := refresh.StoppedFor(p.ID, p.Grant); stopped || refresh.Off {
				return none, ""
			}
		}
		return s, p.Grant
	}
	return none, ""
}

func (r claudeLaneReader) ReadClaudeLaneUsage(ctx context.Context, a config.Agent) supervise.ClaudeLaneUsage {
	disabled := supervise.ClaudeLaneUsage{Disabled: true}
	if !r.supported {
		return disabled
	}
	dir, err := accountsDirectory(r.dir)
	if err != nil {
		return supervise.ClaudeLaneUsage{}
	}
	s, grant := r.selection(dir, a)
	if grant == "" {
		return disabled
	}
	current := func(a config.Agent) bool {
		fresh, id := r.selection(dir, a)
		return grant == id && s.same(fresh)
	}
	guard, err := accounts.CheckGuard(dir, a.Account)
	if err != nil {
		return supervise.ClaudeLaneUsage{}
	}
	defer guard.Release()
	env := accountQuotaExecutionEnvironment(s.Entry, os.Environ())
	if ctx.Err() != nil || !current(a) {
		return supervise.ClaudeLaneUsage{}
	}
	raw, err := r.read(ctx, s.Entry.CLI, env, s.Entry.Workdir)
	details, reason := accountClaudeQuotaParse(raw, err)
	if ctx.Err() != nil || reason != "" || details == nil || details.Partial || !current(a) {
		return supervise.ClaudeLaneUsage{}
	}
	u := supervise.ClaudeLaneUsage{Current: current}
	for _, b := range details.Buckets {
		for _, w := range b.Windows {
			u.Windows = append(u.Windows, runner.UsageReading{Key: b.Key, Used: w.UsedPercent, ResetsAt: w.ResetsAt})
		}
	}
	return u
}
