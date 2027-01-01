package supervise

import (
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) noteUsageLimit(target string, agent config.Agent, obs decide.Observation) {
	if t.opts.DryRun {
		return
	}
	latest, others, err := state.LoadUsageLimits(t.loop.StateDir)
	if err != nil {
		t.warn("%s could not be read, so it was left as it is and requested lanes are refused; a person moves %s out of the loop's state directory: %v", state.UsageLimitFileName, snapshot.FileWords("it", state.UsageLimitFileName), err)
		return
	}
	limited := obs.ErrorClass == decide.ErrRateLimit && obs.ResetsAt.After(t.now)
	healthy := obs.State == decide.Idle || obs.State == decide.Active
	if latest != nil {
		others = append(others, *latest)
	}
	kept := []state.UsageLimit{}
	for _, o := range others {
		if o.ResetsAt.After(t.now) && (o.Target != target || !limited && !healthy) {
			o.ConfigDir = ""
			kept = append(kept, o)
		}
	}
	var u *state.UsageLimit
	if limited {
		u = &state.UsageLimit{Target: target, Provider: agent.Provider, Window: obs.LimitWindow, ResetsAt: obs.ResetsAt.UTC(), ObservedAt: t.now}
		if agent.Adapter == "claude" || agent.Adapter == "codex" {
			u.Provider = nativelane.RouteProvider(agent)
			u.MoveLogin = nativelane.MoveLogin(agent)
			u.MoveWindows = obs.MoveWindows
			u.MoveLoginBlocked = obs.MoveLoginBlocked
			if state.PlainModelName(agent.Model()) {
				u.MoveModel = agent.Model()
			}
		}
		if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" && filepath.IsAbs(dir) && len(dir) <= 4096 {
			u.ConfigDir = filepath.Clean(dir)
		}
	}
	if err := state.SaveUsageLimit(t.loop.StateDir, u, kept...); err != nil {
		t.warn("the usage limit record could not be updated: %v", err)
	}
}

func (t *tick) noteLaneLimit(f decide.LaneFacts) {
	if !f.Verified || !f.Errored || !f.ClassKnown || f.Class != decide.ErrRateLimit || !f.ResetsAt.After(t.now) {
		return
	}
	t.lanesAtLimit++
	if f.ResetsAt.After(t.lanesLimitUntil) {
		t.lanesLimitUntil, t.lanesLimitWindow = f.ResetsAt, f.Window
	}
}

var processStart = time.Now()

var routeAccountCapturedAt = func() time.Time { return processStart }

func (t *tick) noteRouteAccount(agent config.Agent) {
	if t.opts.DryRun || agent.BB == nil || agent.BB.Thread == "" || agent.Provider != "claude-code" || os.Getenv("BB_THREAD_ID") != agent.BB.Thread || os.Getenv("CLAUDECODE") != "1" {
		return
	}
	if accounts.LoginSelector(agent.Provider, accounts.EnvironmentNames(os.Environ())) != "" {
		return
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	cwd, err := os.Getwd()
	settingsDir := dir
	if settingsDir == "" {
		home, _ := os.UserHomeDir()
		settingsDir = accounts.ClaudeDefaultDirectory(home)
	}
	if err != nil || settingsDir == "" || accounts.ClaudeSettingsSelector(accounts.ClaudeSettingsPaths(settingsDir, accounts.ProjectDirectories(cwd)...)) != "" {
		return
	}
	switch {
	case dir == "":
		_, err = state.NoteRouteAccountUnset(t.loop.StateDir, agent.Provider, state.RouteAccountFromSupervisor, routeAccountCapturedAt(), t.now)
	case filepath.IsAbs(dir) && len(dir) <= 4096:
		_, err = state.NoteRouteAccount(t.loop.StateDir, agent.Provider, dir, state.RouteAccountFromSupervisor, routeAccountCapturedAt(), t.now)
	default:
		return
	}
	if err != nil {
		t.warn("the route account observation could not be recorded: %v", err)
	}
}
