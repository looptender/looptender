package nativelane

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

const CodexLaneSandbox = "workspace-write"

func SupportedProvider(provider string) bool {
	return provider == "claude-code" || provider == "codex" || provider == "antigravity"
}

const CodexFlagsCheckedVersion = "0.173.0"

var codexRefusedFlags = map[string]bool{
	"--dangerously-bypass-approvals-and-sandbox": true,
	"--dangerously-bypass-hook-trust":            true,
	"--yolo":                                     true,
	"--full-auto":                                true,
	"--approve-for-me":                           true,
	"--trust":                                    true,
	"-a":                                         true,
	"--ask-for-approval":                         true,
	"-s":                                         true,
	"--sandbox":                                  true,
	"--add-dir":                                  true,
	"-C":                                         true,
	"--cd":                                       true,
	"--worktree":                                 true,
	"-p":                                         true,
	"--profile":                                  true,
	"--remote":                                   true,
	"--remote-auth-token-env":                    true,
	"--ignore-rules":                             true,
	"--ignore-user-config":                       true,
	"--enable":                                   true,
	"--disable":                                  true,
	"-o":                                         true,
	"--output-last-message":                      true,
	"--cyber-access-program":                     true,
}

var codexJoinedShortFlags = []string{"-s", "-a", "-C", "-p", "-o"}

var codexRefusedSettingPrefixes = []string{"sandbox", "approval", "approvals", "auto_review", "apps", "profile", "profiles", "permissions", "default_permissions", "features", "hooks", "notify", "allow_symlinked_codex_home", "writable_roots", "projects", "mcp_servers"}

func codexRefusedFlag(name string) string {
	if codexRefusedFlags[name] {
		return name
	}
	for _, flag := range codexJoinedShortFlags {
		if strings.HasPrefix(name, flag) {
			return flag
		}
	}
	return ""
}

func codexRefusedSetting(arg string) (string, bool) {
	key, _, _ := strings.Cut(arg, "=")
	key = strings.Trim(strings.TrimSpace(key), `"'`)
	if key == "" {
		return "", true
	}
	first, _, _ := strings.Cut(key, ".")
	first = strings.Trim(first, `"'`)
	for _, p := range codexRefusedSettingPrefixes {
		if first == p || strings.HasPrefix(first, p+"_") {
			switch key {
			case "sandbox_mode", "sandbox_permissions", "approval_policy",
				"sandbox_workspace_write.writable_roots", "sandbox_workspace_write.network_access":
				return key, true
			}
			return p, true
		}
	}
	return "", false
}

func RouteProvider(a config.Agent) string {
	switch a.Adapter {
	case "claude":
		return "claude-code"
	case "codex", "antigravity":
		return a.Adapter
	}
	if a.Provider != "" {
		return a.Provider
	}
	return a.Adapter
}

func CheckRoute(a config.Agent, laneProvider string) error {
	if p := RouteProvider(a); p != laneProvider {
		return &RouteRefusal{Reason: RefusedProvider, Provider: p, LaneProvider: laneProvider, err: fmt.Errorf("native lanes: route provider %q is not this loop's lane provider %q; a person names another lane provider with `looptender lanes enable --provider`", p, laneProvider)}
	}
	switch {
	case a.Adapter == "claude" && a.Claude != nil:
		return nil
	case a.Adapter == "codex" && a.Codex != nil:
		return checkCodexRoute(*a.Codex)
	case a.Adapter == "antigravity" && a.Antigravity != nil:
		return checkAntigravityRoute(*a.Antigravity)
	}
	return unsupportedRoute(a)
}

func (f File) CheckLaneRoute(stateDir string, a config.Agent) error {
	return f.checkLaneRoute(stateDir, a, AntigravityLanesVerified)
}

func (f File) checkLaneRoute(stateDir string, a config.Agent, verified bool) error {
	if f.LaneGit {
		if a.Adapter != "codex" {
			return &RouteRefusal{Reason: RefusedProvider, Provider: RouteProvider(a), LaneProvider: f.Provider(), err: errors.New("native lanes: lane Git is for Codex lanes only")}
		}
		if _, err := profileStateDir(stateDir); err != nil {
			return &RouteRefusal{Reason: RefusedLaneGitFolder, err: err}
		}
	}
	if err := CheckRoute(a, f.Provider()); err != nil {
		return err
	}
	if a.Adapter == "antigravity" && !verified {
		return ErrAntigravityTrial
	}
	return nil
}

func checkCodexRoute(c config.Codex) error {
	if c.Sandbox != CodexLaneSandbox {
		got := c.Sandbox
		if got == "" {
			got = "unset (Codex's read-only default)"
		}
		return &RouteRefusal{Reason: RefusedCodexSandbox, err: fmt.Errorf("native lanes: a Codex lane route needs sandbox: %s; this route's sandbox is %s", CodexLaneSandbox, got)}
	}
	for i := 0; i < len(c.ExtraArgs); i++ {
		arg := c.ExtraArgs[i]
		name, value, joined := strings.Cut(arg, "=")
		var setting string
		switch {
		case arg == "-c" || arg == "--config":
			if i+1 < len(c.ExtraArgs) {
				i++
				setting = c.ExtraArgs[i]
			}
		case name == "--config" && joined:
			setting = value
		case strings.HasPrefix(arg, "-c") && !strings.HasPrefix(arg, "--"):
			setting = arg[2:]
		default:
			if flag := codexRefusedFlag(name); flag != "" {
				return &RouteRefusal{Reason: RefusedCodexArgument, Argument: flag, err: fmt.Errorf("native lanes: a Codex lane route cannot carry %s in extra_args; the lane's sandbox and folders are the ones shown at lanes enable", flag)}
			}
		}
		if setting != "" || arg == "-c" || arg == "--config" {
			if category, refused := codexRefusedSetting(setting); refused {
				return &RouteRefusal{Reason: RefusedCodexArgument, Argument: category, err: fmt.Errorf("native lanes: a Codex lane route cannot set %q in extra_args; the lane's sandbox, approvals and folders are the ones shown at lanes enable", category)}
			}
		}
	}
	return nil
}

func LaneAgent(a config.Agent, worktree, handoff, id string) (config.Agent, error) {
	return LaneAgentWith(a, worktree, handoff, id, false)
}

func LaneAgentWith(a config.Agent, worktree, handoff, id string, ownFolders bool) (config.Agent, error) {
	switch {
	case a.Adapter == "antigravity" && a.Antigravity != nil:
		c := *a.Antigravity
		if err := checkAntigravityRoute(c); err != nil {
			return config.Agent{}, err
		}
		c.Workdir, c.AddDirs, c.Env = worktree, []string{filepath.Dir(handoff)}, laneEnv(c.Env, handoff, id)
		a.Antigravity = &c
		return a, nil
	case a.Adapter == "claude" && a.Claude != nil:
		c := *a.Claude
		c.Workdir = worktree
		c.Env = laneEnv(c.Env, handoff, id)
		c.ExtraArgs = append([]string(nil), c.ExtraArgs...)
		if ownFolders {
			args, err := narrowClaudeLaneRules(withoutClaudeAddDirs(c.ExtraArgs), handoff, id)
			if err != nil {
				return config.Agent{}, err
			}
			c.ExtraArgs = args
		}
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
		c.WritableRoots, c.NetworkAccess = nil, false
		c.AddDirs = []string{filepath.Dir(handoff)}
		a.Codex = &c
		return a, nil
	}
	return config.Agent{}, unsupportedRoute(a)
}

func withoutClaudeAddDirs(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--add-dir":
			i++
		case strings.HasPrefix(args[i], "--add-dir="):
		default:
			out = append(out, args[i])
		}
	}
	return out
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

func SpentUntil(stateDir, route string, now time.Time) (time.Time, error) {
	latest, others, err := state.LoadUsageLimits(stateDir)
	if err != nil {
		return time.Time{}, ErrWindowUnknown
	}
	if until, spent := WindowSpent(latest, route, now); spent {
		return until, nil
	}
	for i := range others {
		if until, spent := WindowSpent(&others[i], route, now); spent {
			return until, nil
		}
	}
	return time.Time{}, nil
}

func WindowSpent(u *state.UsageLimit, route string, now time.Time) (time.Time, bool) {
	if u == nil || u.Target != route || !u.ResetsAt.After(now) {
		return time.Time{}, false
	}
	return u.ResetsAt, true
}

func LoopRepos(cfg *config.Config) []string {
	if len(cfg.Loop.Progress.Repositories) > 0 {
		out := make([]string, 0, len(cfg.Loop.Progress.Repositories))
		for _, r := range cfg.Loop.Progress.Repositories {
			if filepath.IsAbs(r) {
				out = append(out, filepath.Clean(r))
			}
		}
		return out
	}
	if cfg.Loop.Antigravity != nil && filepath.IsAbs(cfg.Loop.Antigravity.Workdir) {
		return []string{filepath.Clean(cfg.Loop.Antigravity.Workdir)}
	}
	if cfg.Loop.Claude != nil && filepath.IsAbs(cfg.Loop.Claude.Workdir) {
		return []string{filepath.Clean(cfg.Loop.Claude.Workdir)}
	}
	if cfg.Loop.Codex != nil && filepath.IsAbs(cfg.Loop.Codex.Workdir) {
		return []string{filepath.Clean(cfg.Loop.Codex.Workdir)}
	}
	return nil
}

func RepoAllowed(allowed []string, repo string) bool {
	if !filepath.IsAbs(repo) {
		return false
	}
	clean := filepath.Clean(repo)
	for _, a := range allowed {
		if clean == a {
			return true
		}
	}
	return false
}
