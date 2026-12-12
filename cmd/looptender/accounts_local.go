package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
)

func attachLocalAccountStatus(v *accounts.View, f accounts.File, env []string, now time.Time) {
	if v == nil || len(v.Cards) != len(f.Entries) {
		return
	}
	for i, e := range f.Entries {
		if v.Cards[i].Auth.State != "unchecked" {
			continue
		}
		dir, provider, ok := localAccountCredentialDir(e, env)
		if !ok {
			continue
		}
		switch state := login.LocalFileState(provider, dir, now); state {
		case login.LocalFileMissing:
			if st, err := os.Lstat(dir); err == nil && st.IsDir() {
				v.Cards[i].LocalAuth = state
			}
		default:
			v.Cards[i].LocalAuth = state
		}
	}
}

func localAccountCredentialDir(e accounts.Entry, env []string) (dir, provider string, ok bool) {
	switch e.Provider {
	case "codex":
		if e.Mode == "explicit_directory" {
			return e.Directory, login.ProviderCodex, e.Directory != ""
		}
		if e.Mode != "inherited" {
			return "", "", false
		}
		if h := lookupEnvSlice(env, "CODEX_HOME"); h != "" {
			return h, login.ProviderCodex, true
		}
		if home := lookupEnvSlice(env, "HOME"); home != "" {
			return filepath.Join(home, ".codex"), login.ProviderCodex, true
		}
	case "claude-code":
		if runtime.GOOS == "darwin" {
			return "", "", false
		}
		if e.Mode == "explicit_directory" {
			return e.Directory, login.ProviderClaude, e.Directory != ""
		}
		if e.Mode != "inherited" {
			return "", "", false
		}
		if c := lookupEnvSlice(env, "CLAUDE_CONFIG_DIR"); c != "" {
			return c, login.ProviderClaude, true
		}
		if home := lookupEnvSlice(env, "HOME"); home != "" {
			return filepath.Join(home, ".claude"), login.ProviderClaude, true
		}
	}
	return "", "", false
}

func lookupEnvSlice(env []string, key string) string {
	for _, pair := range env {
		k, v, ok := strings.Cut(pair, "=")
		if ok && k == key {
			return v
		}
	}
	return ""
}
