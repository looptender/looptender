package accounts

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

var claudeNotLogin = map[string]bool{
	"ANTHROPIC_MODEL":                true,
	"ANTHROPIC_SMALL_FAST_MODEL":     true,
	"ANTHROPIC_DEFAULT_OPUS_MODEL":   true,
	"ANTHROPIC_DEFAULT_SONNET_MODEL": true,
	"ANTHROPIC_DEFAULT_HAIKU_MODEL":  true,
	"CLAUDE_CODE_MESSAGING_TOKEN":    true,
}

var codexNotLogin = map[string]bool{
	"CODEX_SANDBOX":                  true,
	"CODEX_SANDBOX_NETWORK_DISABLED": true,
}

var claudeLoginWords = []string{"OAUTH", "API_KEY", "KEY", "TOKEN", "AUTH", "CREDENTIAL", "ACCOUNT", "SECURE", "LOGIN", "PROFILE", "BEDROCK", "VERTEX", "FOUNDRY", "CONFIG"}

func selectsLogin(provider, name string) bool {
	n := strings.ToUpper(strings.TrimSpace(name))
	if n == "" || n == strings.ToUpper(LoginDirectoryVariable(provider)) {
		return false
	}
	switch provider {
	case "claude-code":
		if claudeNotLogin[n] {
			return false
		}
		if strings.HasPrefix(n, "ANTHROPIC_") || strings.HasPrefix(n, "AWS_BEARER_TOKEN_BEDROCK") {
			return true
		}
		rest, ok := strings.CutPrefix(n, "CLAUDE_CODE_")
		if !ok {
			rest, ok = strings.CutPrefix(n, "CLAUDE_")
		}
		if !ok {
			return false
		}
		if strings.HasPrefix(rest, "USE_") {
			return true
		}
		for _, w := range claudeLoginWords {
			if strings.Contains(rest, w) {
				return true
			}
		}
	case "codex":
		if codexNotLogin[n] {
			return false
		}
		return strings.HasPrefix(n, "OPENAI_") || strings.HasPrefix(n, "CODEX_")
	}
	return false
}

func LoginSelectors(provider string, names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		if selectsLogin(provider, n) && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func LoginSelector(provider string, names []string) string {
	if all := LoginSelectors(provider, names); len(all) > 0 {
		return all[0]
	}
	return ""
}

func EnvironmentNames(environ []string) []string {
	var out []string
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if ok && name != "" && value != "" {
			out = append(out, name)
		}
	}
	return out
}

const maxLoginSettingsBytes = 1 << 20

var settingsLoginWords = []string{"auth", "key", "token", "login", "credential", "helper", "provider", "account", "profile", "base_url", "baseurl"}

var claudeSettingsNotLogin = map[string]bool{
	"includeCoAuthoredBy": true,
}

func settingsKeySelectsLogin(key string) bool {
	k := strings.ToLower(strings.Trim(key, `"' `))
	for _, w := range settingsLoginWords {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

var ClaudeManagedSettings = claudeManagedSettings

func claudeManagedSettings() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Library/Application Support/ClaudeCode/managed-settings.json"}
	case "windows":
		return []string{`C:\Program Files\ClaudeCode\managed-settings.json`, `C:\ProgramData\ClaudeCode\managed-settings.json`}
	}
	return []string{"/etc/claude-code/managed-settings.json"}
}

var CodexManagedConfig = codexManagedConfig

func codexManagedConfig() []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	return []string{"/etc/codex/managed_config.toml", "/etc/codex/requirements.toml"}
}

func readLoginSettings(path string) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		if info, err = os.Stat(path); err != nil {
			return nil, true, err
		}
	}
	if !info.Mode().IsRegular() {
		return nil, true, errors.New("not a regular file")
	}
	if info.Size() > maxLoginSettingsBytes {
		return nil, true, errors.New("too large")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, true, errors.New("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxLoginSettingsBytes+1))
	if err != nil {
		return nil, true, err
	}
	if len(b) > maxLoginSettingsBytes {
		return nil, true, errors.New("too large")
	}
	return b, true, nil
}

func ClaudeSettingsSelector(paths []string) string {
	for _, p := range paths {
		b, found, err := readLoginSettings(p)
		if !found {
			continue
		}
		if err != nil {
			return "unreadable " + filepath.Base(p)
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal(b, &doc) != nil {
			return "unreadable " + filepath.Base(p)
		}
		keys := make([]string, 0, len(doc))
		for k := range doc {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !claudeSettingsNotLogin[k] && settingsKeySelectsLogin(k) {
				return k + " in " + filepath.Base(p)
			}
		}
		raw, ok := doc["env"]
		if !ok {
			continue
		}
		var env map[string]json.RawMessage
		if json.Unmarshal(raw, &env) != nil {
			return "unreadable " + filepath.Base(p)
		}
		names := make([]string, 0, len(env))
		for k := range env {
			names = append(names, k)
		}
		if _, ok := env[LoginDirectoryVariable("claude-code")]; ok {
			return LoginDirectoryVariable("claude-code") + " in " + filepath.Base(p)
		}
		if n := LoginSelector("claude-code", names); n != "" {
			return n + " in " + filepath.Base(p)
		}
	}
	return ""
}

func CodexConfigSelector(paths []string) string {
	for _, p := range paths {
		b, found, err := readLoginSettings(p)
		if !found {
			continue
		}
		if err != nil {
			return "unreadable " + filepath.Base(p)
		}
		if k := codexConfigLoginKey(b); k != "" {
			return k + " in " + filepath.Base(p)
		}
	}
	return ""
}

func codexConfigLoginKey(b []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), maxLoginSettingsBytes)
	toolTable := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			parts := tomlKeyParts(strings.Trim(line, "[] \t"))
			toolTable = len(parts) > 0 && parts[0] == "mcp_servers"
			if toolTable {
				continue
			}
			for _, k := range parts {
				if settingsKeySelectsLogin(k) {
					return k
				}
			}
			continue
		}
		key, _, ok := strings.Cut(line, "=")
		if !ok || toolTable {
			continue
		}
		parts := tomlKeyParts(key)
		if len(parts) > 0 && parts[0] == "mcp_servers" {
			continue
		}
		for _, k := range parts {
			if settingsKeySelectsLogin(k) {
				return k
			}
		}
	}
	if sc.Err() != nil {
		return "unreadable"
	}
	return ""
}

func tomlKeyParts(key string) []string {
	var out []string
	for _, part := range strings.Split(strings.TrimSpace(key), ".") {
		if k := strings.Trim(part, `"' `); k != "" {
			out = append(out, k)
		}
	}
	return out
}

func ClaudeSettingsPaths(configDir string, projectDirs ...string) []string {
	var out []string
	if configDir != "" {
		out = append(out, filepath.Join(configDir, "settings.json"), filepath.Join(configDir, "settings.local.json"))
	}
	for _, d := range projectDirs {
		if d != "" {
			out = append(out, filepath.Join(d, ".claude", "settings.json"), filepath.Join(d, ".claude", "settings.local.json"))
		}
	}
	return append(out, ClaudeManagedSettings()...)
}

func CodexConfigPaths(codexHome string, projectDirs ...string) []string {
	var out []string
	if codexHome != "" {
		out = append(out, filepath.Join(codexHome, "config.toml"))
	}
	for _, d := range projectDirs {
		if d != "" {
			out = append(out, filepath.Join(d, ".codex", "config.toml"))
		}
	}
	return append(out, CodexManagedConfig()...)
}

func ProjectDirectories(dir string) []string {
	var out []string
	if dir == "" || !filepath.IsAbs(dir) {
		return nil
	}
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		out = append(out, d)
		if filepath.Dir(d) == d {
			return out
		}
	}
}

func EntryLoginSetting(e Entry, home string) string {
	dir := e.Directory
	if e.Mode != "explicit_directory" {
		dir = ""
		if filepath.IsAbs(home) {
			dir = filepath.Join(home, map[string]string{"claude-code": ".claude", "codex": ".codex"}[e.Provider])
		}
	}
	switch e.Provider {
	case "claude-code":
		if dir == "" {
			return "unreadable settings.json"
		}
		return ClaudeSettingsSelector(ClaudeSettingsPaths(dir))
	case "codex":
		if dir == "" {
			return "unreadable config.toml"
		}
		return CodexConfigSelector(CodexConfigPaths(dir))
	}
	return ""
}
