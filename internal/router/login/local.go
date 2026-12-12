package login

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

const (
	LocalFilePresent = "file_present"
	LocalFileExpired = "file_expired"
	LocalFileMissing = "file_missing"
)

type claudeExpiryOnly struct {
	ClaudeAiOauth *struct {
		ExpiresAt int64 `json:"expiresAt"`
	} `json:"claudeAiOauth"`
}

type codexTokenOnly struct {
	Tokens *struct {
		AccessToken string `json:"access_token"`
	} `json:"tokens"`
}

type expiryClaimOnly struct {
	Exp int64 `json:"exp"`
}

func LocalFileState(provider, dir string, now time.Time) string {
	return localFileState(provider, dir, now, defaultOwnUID())
}

func localFileState(provider, dir string, now time.Time, ownUID int) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	var (
		expires time.Time
		err     error
	)
	switch provider {
	case ProviderClaude:
		expires, err = claudeFileExpiry(dir, ownUID)
	case ProviderCodex:
		expires, err = codexFileExpiry(dir, ownUID)
	default:
		return ""
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return LocalFileMissing
	case err != nil:
		return ""
	case !expires.After(now):
		return LocalFileExpired
	}
	return LocalFilePresent
}

func claudeFileExpiry(dir string, ownUID int) (time.Time, error) {
	raw, err := readPrivateFile(filepath.Join(dir, claudeCredentialsFile), ownUID)
	if err != nil {
		return time.Time{}, err
	}
	var doc claudeExpiryOnly
	if json.Unmarshal(raw, &doc) != nil || doc.ClaudeAiOauth == nil || doc.ClaudeAiOauth.ExpiresAt <= 0 {
		return time.Time{}, ErrInvalid
	}
	exp := doc.ClaudeAiOauth.ExpiresAt
	if exp < 1_000_000_000_000 {
		return time.Unix(exp, 0), nil
	}
	return time.UnixMilli(exp), nil
}

func codexFileExpiry(dir string, ownUID int) (time.Time, error) {
	store, err := codexCredentialStore(dir, ownUID)
	if err != nil {
		return time.Time{}, err
	}
	if store != "" && store != "file" {
		return time.Time{}, ErrUnsupportedStore
	}
	raw, err := readPrivateFile(filepath.Join(dir, codexAuthFile), ownUID)
	if err != nil {
		return time.Time{}, err
	}
	var doc codexTokenOnly
	if json.Unmarshal(raw, &doc) != nil || doc.Tokens == nil {
		return time.Time{}, ErrInvalid
	}
	parts := strings.Split(doc.Tokens.AccessToken, ".")
	if len(parts) != 3 || parts[1] == "" {
		return time.Time{}, ErrInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, ErrInvalid
	}
	var claim expiryClaimOnly
	if json.Unmarshal(payload, &claim) != nil || claim.Exp <= 0 {
		return time.Time{}, ErrInvalid
	}
	return time.Unix(claim.Exp, 0), nil
}
