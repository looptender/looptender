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
}

var codexNotLogin = map[string]bool{
	"CODEX_SANDBOX":                  true,
	"CODEX_SANDBOX_NETWORK_DISABLED": true,
}

func selectsLogin(provider, name string) bool {
	n := strings.ToUpper(strings.TrimSpace(name))
	if n == "" || n == strings.ToUpper(LoginDirectoryVariable(provider)) {
		return false
	}
	switch provider {
	case "claude-code":
		switch {
		case claudeNotLogin[n]:
			return false
		case strings.HasPrefix(n, "ANTHROPIC_"):
			return true
		case strings.HasPrefix(n, "CLAUDE_CODE_") && (strings.Contains(n, "OAUTH") || strings.Contains(n, "API_KEY") || strings.Contains(n, "USE_")):
			return true
		case strings.HasPrefix(n, "CLAUDE_") && strings.Contains(n, "CONFIG"):
			return true
		case strings.HasPrefix(n, "AWS_BEARER_TOKEN_BEDROCK"):
			return true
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

var claudeSettingsLoginKeys = []string{"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "forceLoginMethod", "forceLoginOrgUUID"}

var codexConfigLoginKeys = map[string]bool{
	"model_provider":              true,
	"model_providers":             true,
	"preferred_auth_method":       true,
	"forced_login_method":         true,
	"forced_chatgpt_workspace_id": true,
	"profile":                     true,
	"chatgpt_base_url":            true,
	"cli_auth_credentials_store":  true,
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

func readLoginSettings(path string) ([]byte, bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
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
		for _, k := range claudeSettingsLoginKeys {
			if _, ok := doc[k]; ok {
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
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			header := strings.Trim(line, "[] \t")
			for _, part := range strings.Split(header, ".") {
				if k := strings.Trim(part, `"' `); codexConfigLoginKeys[k] {
					return k
				}
			}
			continue
		}
		key, _, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		parts := strings.Split(strings.TrimSpace(key), ".")
		if k := strings.Trim(parts[len(parts)-1], `"' `); codexConfigLoginKeys[k] {
			return k
		}
	}
	if sc.Err() != nil {
		return "unreadable"
	}
	return ""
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
	return out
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
