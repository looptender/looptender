package nativelane

import (
	"path/filepath"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
)

func LoopAgents(cfg *config.Config) []config.Agent {
	agents := codexreach.Routes(cfg)
	if !config.ObservedOnly(cfg.Loop.Adapter) {
		return agents
	}
	f, _, err := Load(cfg.Loop.StateDir)
	if err != nil {
		return agents
	}
	for _, l := range f.Lanes {
		if l.Adapter != "codex" {
			continue
		}
		dirs := []string{OutDir(cfg.Loop.StateDir, l.ID)}
		if l.ProfileNonce != "" {
			dirs = append(dirs, filepath.Join(LaneDir(cfg.Loop.StateDir, l.ID), LaneGitDirName))
		}
		c := config.Codex{Workdir: l.Worktree, Sandbox: CodexLaneSandbox, AddDirs: dirs}
		if route, ok := cfg.LaneRoute(l.Route); ok && route.Codex != nil {
			c.Env = route.Codex.Env
		}
		agents = append(agents, config.Agent{Adapter: l.Adapter, Codex: &c})
	}
	return agents
}

func LaneRouteAgents(cfg *config.Config) []config.Agent {
	var agents []config.Agent
	for _, r := range cfg.Loop.LaneRoutes {
		worktree := filepath.Join(LaneDir(cfg.Loop.StateDir, r.ID), worktreeName)
		if a, err := LaneAgentWith(r.Agent, worktree, HandoffPath(cfg.Loop.StateDir, r.ID), r.ID, cfg.Loop.LanesOwnFoldersOnly); err == nil {
			agents = append(agents, a)
		}
	}
	return agents
}
