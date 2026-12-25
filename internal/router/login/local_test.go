package login

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

const decoy = "decoy-fictional-token-value"

func writeLocal(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLocalFileStateReadsOnlyPresenceAndExpiry(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	fresh := makeJWT(t, map[string]any{"exp": now.Add(time.Hour).Unix(), "sub": decoy})
	stale := makeJWT(t, map[string]any{"exp": now.Add(-time.Hour).Unix(), "sub": decoy})
	cases := []struct {
		name, provider, file, body, config, want string
	}{
		{"claude present, token not a string", ProviderClaude, claudeCredentialsFile, `{"claudeAiOauth":{"accessToken":{"decoy":"` + decoy + `"},"refreshToken":"` + decoy + `","expiresAt":` + itoa(now.Add(time.Hour).UnixMilli()) + `}}`, "", LocalFilePresent},
		{"claude expiry in seconds", ProviderClaude, claudeCredentialsFile, `{"claudeAiOauth":{"accessToken":"` + decoy + `","expiresAt":` + itoa(now.Add(time.Hour).Unix()) + `}}`, "", LocalFilePresent},
		{"claude expired", ProviderClaude, claudeCredentialsFile, `{"claudeAiOauth":{"accessToken":"` + decoy + `","expiresAt":` + itoa(now.Add(-time.Hour).UnixMilli()) + `}}`, "", LocalFileExpired},
		{"claude no expiry", ProviderClaude, claudeCredentialsFile, `{"claudeAiOauth":{"accessToken":"` + decoy + `"}}`, "", ""},
		{"claude missing", ProviderClaude, "", "", "", LocalFileMissing},
		{"codex present, account id not a string", ProviderCodex, codexAuthFile, `{"tokens":{"access_token":"` + fresh + `","refresh_token":"` + decoy + `","account_id":{"decoy":"` + decoy + `"}}}`, "", LocalFilePresent},
		{"codex expired", ProviderCodex, codexAuthFile, `{"tokens":{"access_token":"` + stale + `"}}`, "", LocalFileExpired},
		{"codex token not a JWT", ProviderCodex, codexAuthFile, `{"tokens":{"access_token":"` + decoy + `"}}`, "", ""},
		{"codex keyring store", ProviderCodex, codexAuthFile, `{"tokens":{"access_token":"` + fresh + `"}}`, "cli_auth_credentials_store = \"keyring\"\n", ""},
		{"codex missing", ProviderCodex, "", "", "", LocalFileMissing},
		{"other provider", "grok", "", "", "", ""},
	}
	for _, c := range cases {
		if runtime.GOOS == "windows" {
			c.want = ""
		}
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.file != "" {
				writeLocal(t, dir, c.file, c.body)
			}
			if c.config != "" {
				writeLocal(t, dir, codexConfigFile, c.config)
			}
			if got := LocalFileState(c.provider, dir, now); got != c.want {
				t.Fatalf("state = %q, want %q", got, c.want)
			}
		})
	}
	if got := LocalFileState(ProviderCodex, "", now); got != "" {
		t.Fatalf("empty directory: %q", got)
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
