package nativelane

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

const CodexLaneSandbox = "workspace-write"

func SupportedProvider(provider string) bool {
	return provider == "claude-code" || provider == "codex"
}

var codexRefusedFlags = map[string]bool{
	"--dangerously-bypass-approvals-and-sandbox": true,
	"--yolo":             true,
	"--full-auto":        true,
	"--approve-for-me":   true,
	"--trust":            true,
	"-a":                 true,
	"--ask-for-approval": true,
	"-s":                 true,
	"--sandbox":          true,
	"--add-dir":          true,
	"-C":                 true,
	"--cd":               true,
}

var codexRefusedSettings = []string{"sandbox_mode", "writable_roots", "approval_policy", "sandbox_workspace_write.exclude"}

func RouteProvider(a config.Agent) string {
	if a.Provider != "" {
		return a.Provider
	}
	switch a.Adapter {
	case "claude":
		return "claude-code"
	case "codex":
		return "codex"
	}
	return a.Adapter
}

func CheckRoute(a config.Agent, laneProvider string) error {
	if p := RouteProvider(a); p != laneProvider {
		return fmt.Errorf("native lanes: route provider %q is not this loop's lane provider %q; a person names another lane provider with `looptender lanes enable --provider`", p, laneProvider)
	}
	switch {
	case a.Adapter == "claude" && a.Claude != nil:
		return nil
	case a.Adapter == "codex" && a.Codex != nil:
		return checkCodexRoute(*a.Codex)
	}
	return fmt.Errorf("native lanes: route adapter %q (provider %q) is not supported yet; this build runs headless Claude Code and Codex lanes only", a.Adapter, RouteProvider(a))
}

func checkCodexRoute(c config.Codex) error {
	if c.Sandbox != CodexLaneSandbox {
		got := c.Sandbox
		if got == "" {
			got = "unset (Codex's read-only default)"
		}
		return fmt.Errorf("native lanes: a Codex lane route needs sandbox: %s; this route's sandbox is %s", CodexLaneSandbox, got)
	}
	for _, arg := range c.ExtraArgs {
		name, _, _ := strings.Cut(arg, "=")
		if codexRefusedFlags[name] || joinedShortFlag(arg) {
			return fmt.Errorf("native lanes: a Codex lane route cannot carry %s in extra_args; the lane's sandbox and folders are the ones shown at lanes enable", name)
		}
		for _, key := range codexRefusedSettings {
			if strings.Contains(arg, key) {
				return fmt.Errorf("native lanes: a Codex lane route cannot override %s in extra_args; the lane's sandbox and folders are the ones shown at lanes enable", key)
			}
		}
	}
	return nil
}

func joinedShortFlag(arg string) bool {
	if len(arg) <= 2 || strings.HasPrefix(arg, "--") {
		return false
	}
	switch arg[:2] {
	case "-s", "-a", "-C":
		return true
	}
	return false
}

func LaneAgent(a config.Agent, worktree, handoff, id string) (config.Agent, error) {
	switch {
	case a.Adapter == "claude" && a.Claude != nil:
		c := *a.Claude
		c.Workdir = worktree
		c.Env = laneEnv(c.Env, handoff, id)
		c.ExtraArgs = append([]string(nil), c.ExtraArgs...)
		a.Claude = &c
		return a, nil
	case a.Adapter == "codex" && a.Codex != nil:
		if err := checkCodexRoute(*a.Codex); err != nil {
			return config.Agent{}, err
		}
		c := *a.Codex
		c.Workdir = worktree
		c.Env = laneEnv(c.Env, handoff, id)
		c.ExtraArgs = append([]string(nil), c.ExtraArgs...)
		c.AddDirs = []string{filepath.Dir(handoff)}
		a.Codex = &c
		return a, nil
	}
	return config.Agent{}, fmt.Errorf("native lanes: route adapter %q (provider %q) is not supported yet; this build runs headless Claude Code and Codex lanes only", a.Adapter, RouteProvider(a))
}

func observeAgent(route config.Agent, routeFound bool, l Lane, handoff string) config.Agent {
	if !routeFound || route.Adapter != l.Adapter {
		route = config.Agent{Adapter: l.Adapter}
		switch l.Adapter {
		case "codex":
			route.Codex = &config.Codex{CLI: "codex"}
		default:
			route.Claude = &config.Claude{}
		}
	}
	switch {
	case route.Claude != nil:
		c := *route.Claude
		c.Workdir, c.Env = l.Worktree, laneEnv(c.Env, handoff, l.ID)
		route.Claude = &c
	case route.Codex != nil:
		c := *route.Codex
		c.Workdir, c.Env = l.Worktree, laneEnv(c.Env, handoff, l.ID)
		route.Codex = &c
	}
	return route
}

func laneEnv(base map[string]string, handoff, id string) map[string]string {
	env := make(map[string]string, len(base)+2)
	for k, v := range base {
		env[k] = v
	}
	env[EnvHandoff], env[EnvLaneID] = handoff, id
	return env
}

func WindowSpent(u *state.UsageLimit, route string, now time.Time) (time.Time, bool) {
	if u == nil || u.Target != route || !u.ResetsAt.After(now) {
		return time.Time{}, false
	}
	return u.ResetsAt, true
}
