package main

import (
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

const laneRouteFoldersFix = "set loop.lanes_own_folders_only: true in the configuration so a Claude Code lane drops every --add-dir and gets only its own folders"

func claudeArgsAddDirs(args []string) bool {
	for _, a := range args {
		if a == "--add-dir" || strings.HasPrefix(a, "--add-dir=") {
			return true
		}
	}
	return false
}

func laneRouteFoldersAdvice(cfg *config.Config) string {
	if cfg == nil || cfg.Loop.LanesOwnFoldersOnly {
		return ""
	}
	f, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil || !f.Enabled || f.Provider() != "claude-code" {
		return ""
	}
	routes := []config.Agent{cfg.Loop.Agent}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			routes = append(routes, c.Agent)
		}
	}
	for _, r := range cfg.Loop.LaneRoutes {
		routes = append(routes, r.Agent)
	}
	for _, a := range routes {
		if a.Adapter == "claude" && a.Claude != nil && claudeArgsAddDirs(a.Claude.ExtraArgs) {
			return "native lanes on this loop still inherit the --add-dir folders in a Claude Code lane route's extra_args, such as a coordinator's memory directory or briefs folder"
		}
	}
	return ""
}
