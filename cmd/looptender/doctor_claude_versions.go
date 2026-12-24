package main

import (
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

const claudeProgramsNotAllChecked = " It could not be checked whether that program is still on this device: not every Claude Code program its loops, routes, accounts and PATH lead to could be read."

type claudePrograms struct {
	read    map[string]bool
	sums    map[string]bool
	missed  bool
	service serviceHost
}

func doctorClaudeVersions(r *doctorReport, cfg *config.Config) {
	var here *claudePrograms
	for _, p := range claudeVersionProblems() {
		if p.failed != "" {
			if here == nil {
				here = claudeProgramsHere(cfg)
			}
			if !here.sums[p.failed] {
				if !here.missed {
					continue
				}
				p.text += claudeProgramsNotAllChecked
			}
		}
		r.add("routes.claude_versions", "warning", p.text, p.fix)
	}
}

func claudeProgramsHere(cfg *config.Config) *claudePrograms {
	c := &claudePrograms{read: map[string]bool{}, sums: map[string]bool{}, service: localServiceHost()}
	c.onPath()
	c.usedBy(cfg)
	c.usedByRegisteredLoops()
	c.usedByAccounts()
	return c
}

func (c *claudePrograms) onPath() {
	path, err := runner.FindProgram("claude", os.Getenv("PATH"))
	if err != nil {
		c.missed = true
	}
	if path != "" {
		c.add(path)
	}
}

func (c *claudePrograms) add(path string) {
	if c.read[path] {
		return
	}
	c.read[path] = true
	sum, err := runner.ProgramSHA256(path)
	if err != nil {
		c.missed = true
		return
	}
	c.sums[sum] = true
}

func (c *claudePrograms) usedByRegisteredLoops() {
	dir, err := registryDirectory("")
	if err != nil {
		c.missed = true
		return
	}
	known, err := registry.Load(dir)
	if err != nil {
		c.missed = true
		return
	}
	for _, entry := range known.Entries {
		cfg, err := config.Load(entry.ConfigPath)
		if err != nil {
			c.missed = true
			continue
		}
		c.usedBy(cfg)
	}
}

func (c *claudePrograms) usedByAccounts() {
	known := routeAccountCatalog(doctorAccountsCatalog)
	if known == nil {
		c.missed = true
		return
	}
	for _, entry := range known.Entries {
		if entry.Provider == "claude-code" {
			c.add(accounts.ProgramPath(entry))
		}
	}
}

func (c *claudePrograms) usedBy(cfg *config.Config) {
	agents := []config.Agent{cfg.Loop.Agent}
	addRoutes := func(routes *config.Fallbacks) {
		if routes != nil {
			for _, route := range routes.Candidates {
				agents = append(agents, route.Agent)
			}
		}
	}
	addRoutes(cfg.FallbackSet)
	if st, err := state.Load(cfg.Loop.StateDir); err != nil {
		c.missed = true
	} else {
		addRoutes(effectiveRoutes(cfg, st))
	}
	if cfg.RouteList.Unreadable && cfg.RouteList.Problem != "missing" {
		c.missed = true
	}
	for _, a := range agents {
		if a.Claude != nil {
			c.startedBy(cfg.Loop.StateDir, *a.Claude)
		}
	}
}

func (c *claudePrograms) startedBy(stateDir string, claude config.Claude) {
	if filepath.IsAbs(claude.CLI) {
		c.add(claude.CLI)
		return
	}
	searchPath := os.Getenv("PATH")
	if own, ok := claude.Env["PATH"]; ok {
		searchPath = own
	} else if dir, err := canonicalFuturePath(stateDir); err != nil {
		c.missed = true
	} else if plan, exists, err := readServicePlan(c.service, dir); err != nil {
		c.missed = true
	} else if exists {
		searchPath = plan.SearchPath
	}
	path, err := runner.FindProgram(claude.CLI, searchPath)
	if err != nil || path == "" {
		c.missed = true
		return
	}
	c.add(path)
}
