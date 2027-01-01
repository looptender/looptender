package nativelane

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/textfile"
)

func routeEnvironment(a config.Agent) map[string]string {
	if a.Claude != nil {
		return a.Claude.Env
	}
	if a.Codex != nil {
		return a.Codex.Env
	}
	return nil
}

func homeVariable() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}

func routeFolder(a config.Agent, key string, getenv func(string) string) string {
	if v, ok := routeEnvironment(a)[key]; ok {
		return v
	}
	return getenv(key)
}

func loginOf(a config.Agent, getenv func(string) string) string {
	provider := RouteProvider(a)
	name := accounts.LoginDirectoryVariable(provider)
	if name == "" {
		return ""
	}
	folder := routeFolder(a, name, getenv)
	if folder == "" {
		home := routeFolder(a, homeVariable(), getenv)
		if !filepath.IsAbs(home) {
			return ""
		}
		suffix := ".claude"
		if provider == "codex" {
			suffix = ".codex"
		}
		folder = filepath.Join(home, suffix)
	}
	if !filepath.IsAbs(folder) {
		return ""
	}
	return digestSettings([]string{provider, filepath.Clean(folder)})
}

func MoveLogin(a config.Agent) string { return loginOf(a, os.Getenv) }

const spawnLoginName = "spawn-login.sha256"

func (l Lane) loginEvidence(login string) string {
	return login + "\n" + digestSettings([]any{l.Loop, l.ID, l.Route, l.Adapter, l.SpawnedAt.UTC(), login})
}

func (l Lane) loginForLimits(dir string) string {
	if l.MoveLogin != "" {
		return l.MoveLogin
	}
	raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(LaneDir(dir, l.ID), spawnLoginName), 4*sha256.Size+1)
	if err != nil {
		return ""
	}
	login, _, ok := strings.Cut(string(raw), "\n")
	if !ok || len(login) != 2*sha256.Size || string(raw) != l.loginEvidence(login) {
		return ""
	}
	if _, err := hex.DecodeString(login); err != nil {
		return ""
	}
	return login
}

func digestSettings(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func moveSettings(a config.Agent) string { return settingsAtSpawn(a, os.Getenv) }

func HasMoveEndpoint(a config.Agent) bool {
	for key := range routeEnvironment(a) {
		name := strings.ToUpper(key)
		if a.Adapter == "claude" && (strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE_")) || a.Adapter == "codex" && (strings.HasPrefix(name, "OPENAI_") || strings.HasPrefix(name, "CODEX_")) {
			if strings.HasSuffix(name, "_BASE_URL") || strings.HasSuffix(name, "_API_BASE") || strings.Contains(name, "_ENDPOINT") {
				return true
			}
		}
	}
	return false
}

func settingsAtSpawn(a config.Agent, getenv func(string) string) string {
	env := routeEnvironment(a)
	home := routeFolder(a, homeVariable(), getenv)
	if HasMoveEndpoint(a) || !filepath.IsAbs(home) || SessionHomeOf(a, getenv) == SessionHomeEnvironment {
		return ""
	}
	names := accounts.EnvironmentNames(os.Environ())
	for _, key := range accounts.LoginSelectors(RouteProvider(a), names) {
		if _, configured := env[key]; !configured && getenv(key) != "" {
			return ""
		}
	}
	clean := make(map[string]string, len(env))
	for key, value := range env {
		clean[key] = ""
		if key == "HOME" || key == "USERPROFILE" || key == SessionHomeEnv(a.Adapter) || key == EnvHandoff {
			clean[key] = value
		}
	}
	switch {
	case a.Claude != nil:
		c := *a.Claude
		for _, arg := range c.ExtraArgs {
			if strings.HasPrefix(arg, "-") {
				name, _, _ := strings.Cut(arg, "=")
				switch name {
				case "--allowedTools", "--allowed-tools", "--disallowedTools", "--disallowed-tools", "--add-dir", "--tools":
				default:
					return ""
				}
			}
		}
		c.Env = clean
		a.Claude = &c
	case a.Codex != nil:
		c := *a.Codex
		if len(c.ExtraArgs) > 0 && !onlyCodexEffort(c.ExtraArgs, a.Effort()) {
			return ""
		}
		c.Env = clean
		a.Codex = &c
	default:
		return ""
	}
	return digestSettings(struct {
		Agent config.Agent
		Home  string
	}{a, filepath.Clean(home)})
}

func onlyCodexEffort(args []string, effort string) bool {
	want := config.CodexEffortArgs(effort)
	return len(args) == 2 && args[0] == want[0] && args[1] == want[1]
}
