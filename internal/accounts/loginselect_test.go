package accounts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoginSelectorFailsClosed(t *testing.T) {
	for _, c := range []struct {
		provider, name string
		selects        bool
	}{
		{"claude-code", "ANTHROPIC_API_KEY", true},
		{"claude-code", "ANTHROPIC_PROFILE", true},
		{"claude-code", "ANTHROPIC_EXAMPLE_NEW", true},
		{"claude-code", "ANTHROPIC_FOUNDRY_API_KEY", true},
		{"claude-code", "ANTHROPIC_BASE_URL", true},
		{"claude-code", "CLAUDE_CODE_OAUTH_TOKEN", true},
		{"claude-code", "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", true},
		{"claude-code", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR", true},
		{"claude-code", "CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", true},
		{"claude-code", "CLAUDE_CODE_USE_BEDROCK", true},
		{"claude-code", "CLAUDE_CODE_USE_VERTEX", true},
		{"claude-code", "CLAUDE_CODE_USE_FOUNDRY", true},
		{"claude-code", "CLAUDE_SECURESTORAGE_CONFIG_DIR", true},
		{"claude-code", "AWS_BEARER_TOKEN_BEDROCK", true},
		{"claude-code", "CLAUDE_CODE_CREDENTIALS", true},
		{"claude-code", "CLAUDE_CODE_ACCOUNT_UUID", true},
		{"claude-code", "CLAUDE_CODE_SESSION_ACCESS_TOKEN", true},
		{"claude-code", "CLAUDE_CODE_SKIP_BEDROCK_AUTH", true},
		{"claude-code", "CLAUDE_SECURE_STORAGE", true},
		{"claude-code", "CLAUDE_CODE_EXAMPLE_LOGIN_MODE", true},
		{"claude-code", "CLAUDE_CODE_USE_EXAMPLE", true},
		{"claude-code", "CLAUDE_EXAMPLE_PROFILE", true},
		{"claude-code", "CLAUDE_CODE_MESSAGING_TOKEN", false},
		{"claude-code", "CLAUDE_CODE_ENTRYPOINT", false},
		{"claude-code", "CLAUDE_CODE_SESSION_ID", false},
		{"claude-code", "ANTHROPIC_MODEL", false},
		{"claude-code", "CLAUDE_CONFIG_DIR", false},
		{"claude-code", "CLAUDE_CODE_MAX_RETRIES", false},
		{"claude-code", "CLAUDECODE", false},
		{"claude-code", "OPENAI_API_KEY", false},
		{"codex", "OPENAI_API_KEY", true},
		{"codex", "OPENAI_BASE_URL", true},
		{"codex", "CODEX_API_KEY", true},
		{"codex", "CODEX_EXAMPLE_NEW", true},
		{"codex", "CODEX_HOME", false},
		{"codex", "CODEX_SANDBOX", false},
		{"codex", "ANTHROPIC_API_KEY", false},
	} {
		if got := LoginSelector(c.provider, []string{c.name}) != ""; got != c.selects {
			t.Errorf("%s %s: selects=%v, want %v", c.provider, c.name, got, c.selects)
		}
	}
	if !claudeNotLogin["CLAUDE_CODE_MESSAGING_TOKEN"] || len(claudeNotLogin) != 6 {
		t.Fatalf("exceptions: %v", claudeNotLogin)
	}
	if got := EnvironmentNames([]string{"A=1", "B=", "=x", "C"}); len(got) != 1 || got[0] != "A" {
		t.Fatalf("names: %v", got)
	}
}

func TestClaudeSettingsSelector(t *testing.T) {
	ClaudeManagedSettings = func() []string { return nil }
	t.Cleanup(func() { ClaudeManagedSettings = claudeManagedSettings })
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "settings.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for body, want := range map[string]bool{
		`{"model":"example","env":{"CLAUDE_CODE_MAX_RETRIES":"3"}}`: false,
		`{"apiKeyHelper":"/example/helper"}`:                        true,
		`{"forceLoginMethod":"console"}`:                            true,
		`{"env":{"ANTHROPIC_AUTH_TOKEN":""}}`:                       true,
		`{"env":{"CLAUDE_CONFIG_DIR":"/example"}}`:                  true,
		`{"env":["x"]}`: true,
		`not json`:      true,
	} {
		if got := ClaudeSettingsSelector([]string{write(body)}) != ""; got != want {
			t.Errorf("%s: selects=%v, want %v", body, got, want)
		}
	}
	if got := ClaudeSettingsSelector([]string{filepath.Join(dir, "missing.json")}); got != "" {
		t.Fatalf("a missing file selects %q", got)
	}
}

func TestCodexConfigSelector(t *testing.T) {
	managed := t.TempDir()
	CodexManagedConfig = func() []string {
		return []string{filepath.Join(managed, "managed_config.toml"), filepath.Join(managed, "requirements.toml")}
	}
	t.Cleanup(func() { CodexManagedConfig = codexManagedConfig })
	if err := os.WriteFile(filepath.Join(managed, "requirements.toml"), []byte("forced_login_method = \"api\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CodexConfigSelector(CodexConfigPaths(t.TempDir())); got == "" {
		t.Fatal("a managed requirements file that chooses the login was not read")
	}
	if err := os.Remove(filepath.Join(managed, "requirements.toml")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	for body, want := range map[string]bool{
		"model = \"example\"\n[mcp_servers.example]\ncommand = \"x\"\n": false,
		"# model_provider = \"x\"\n":                                    false,
		"model_provider = \"example\"\n":                                true,
		"preferred_auth_method = \"apikey\"\n":                          true,
		"forced_login_method = \"api\"\n":                               true,
		"profile = \"work\"\n":                                          true,
		"[model_providers.example]\nname = \"x\"\n":                     true,
		"[profiles.work]\nmodel_provider = \"example\"\n":               true,
		"profiles.work.model_provider = \"example\"\n":                  true,
		"cli_auth_credentials_store = \"keyring\"\n":                    true,
	} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := CodexConfigSelector([]string{p}) != ""; got != want {
			t.Errorf("%q: selects=%v, want %v", body, got, want)
		}
	}
}
