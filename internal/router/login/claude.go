package login

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/router/core"
)

const (
	claudeCredentialsFile  = ".credentials.json"
	claudeKeychainBase     = "Claude Code-credentials"
	claudeAccountFile      = ".claude.json"
	defaultKeychainTimeout = 5 * time.Second
	keychainExitNotFound   = 44
	keychainExitNoUI       = 36
	keychainExitAuthFailed = 51
	keychainExitCanceled   = 128
	maxAccountFileBytes    = 32 << 20
)

type claudeAccountPayload struct {
	OAuthAccount *struct {
		AccountUUID string `json:"accountUuid"`
	} `json:"oauthAccount"`
}

type claudePayload struct {
	ClaudeAiOauth *struct {
		AccessToken string `json:"accessToken"`
		ExpiresAt   int64  `json:"expiresAt"`
	} `json:"claudeAiOauth"`
}

func (r *Reader) readClaude(ctx context.Context, sub Subscription) (core.Login, error) {
	var (
		raw []byte
		err error
	)
	if r.osName == "darwin" {
		kc := r.cfg.Keychain
		if kc == nil {
			kc = readMacKeychain
		}
		raw, err = kc(ctx, ClaudeKeychainService(sub.Dir))
	} else {
		if sub.Dir == "" {
			return core.Login{}, &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrInvalid, Detail: "missing directory"}
		}
		raw, err = readPrivateFile(filepath.Join(sub.Dir, claudeCredentialsFile), r.ownUID())
	}
	if err != nil {
		return core.Login{}, wrapStoreError(sub, err)
	}

	var doc claudePayload
	if err := json.Unmarshal(raw, &doc); err != nil || doc.ClaudeAiOauth == nil {
		return core.Login{}, &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrInvalid, Detail: "malformed credentials"}
	}
	tok := strings.TrimSpace(doc.ClaudeAiOauth.AccessToken)
	exp := doc.ClaudeAiOauth.ExpiresAt
	if tok == "" || exp <= 0 {
		return core.Login{}, &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrInvalid, Detail: "missing token or expiry"}
	}
	expires := time.UnixMilli(exp)
	if exp < 1_000_000_000_000 {
		expires = time.Unix(exp, 0)
	}
	account := sub.Account
	if account == "" && r.cfg.ReadAccount {
		account, err = r.readClaudeAccount(sub)
		if err != nil {
			return core.Login{}, err
		}
	}
	return core.Login{
		Authorization: "Bearer " + tok,
		Account:       account,
		Expires:       expires,
	}, nil
}

func (r *Reader) claudeAccountPath(sub Subscription) string {
	if strings.TrimSpace(sub.Dir) != "" {
		return filepath.Join(sub.Dir, claudeAccountFile)
	}
	if r.cfg.Home == "" {
		return ""
	}
	return filepath.Join(r.cfg.Home, claudeAccountFile)
}

func (r *Reader) readClaudeAccount(sub Subscription) (string, error) {
	path := r.claudeAccountPath(sub)
	if path == "" {
		return "", &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrNoAccount}
	}
	raw, err := readCappedFile(path, r.ownUID(), maxAccountFileBytes)
	if err != nil {
		return "", &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrNoAccount}
	}
	var doc claudeAccountPayload
	if json.Unmarshal(raw, &doc) != nil || doc.OAuthAccount == nil || strings.TrimSpace(doc.OAuthAccount.AccountUUID) == "" {
		return "", &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrNoAccount}
	}
	return strings.TrimSpace(doc.OAuthAccount.AccountUUID), nil
}

func ClaudeSelectedDirectory(mode, dir string) string {
	if mode != "explicit_directory" {
		return ""
	}
	return dir
}

func ClaudeSameLogin(a, b string) bool {
	return ClaudeKeychainService(a) == ClaudeKeychainService(b)
}

func ClaudeKeychainService(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return claudeKeychainBase
	}
	resolved := filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = real
	} else if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	sum := sha256.Sum256([]byte(resolved))
	return claudeKeychainBase + "-" + hex.EncodeToString(sum[:])[:8]
}

func readMacKeychain(ctx context.Context, service string) ([]byte, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultKeychainTimeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", service, "-w")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	code := -1
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	}
	return nil, keychainError(code, ctx.Err() != nil)
}

func keychainError(code int, timedOut bool) error {
	switch {
	case timedOut:
		return ErrPrompt
	case code == keychainExitNotFound:
		return ErrNotFound
	case code == keychainExitNoUI:
		return ErrLocked
	case code == keychainExitAuthFailed, code == keychainExitCanceled:
		return ErrDenied
	default:
		return ErrUnavailable
	}
}

func wrapStoreError(sub Subscription, err error) error {
	var le *Error
	if errors.As(err, &le) {
		return err
	}
	kind := err
	switch {
	case errors.Is(err, ErrNotFound):
		kind = ErrNotFound
	case errors.Is(err, ErrLocked):
		kind = ErrLocked
	case errors.Is(err, ErrDenied):
		kind = ErrDenied
	case errors.Is(err, ErrPrompt):
		kind = ErrPrompt
	case errors.Is(err, ErrUntrustedFile):
		kind = ErrUntrustedFile
	case errors.Is(err, ErrInvalid):
		kind = ErrInvalid
	case errors.Is(err, ErrUnsupportedStore):
		kind = ErrUnsupportedStore
	default:
		kind = ErrUnavailable
	}
	return &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: kind}
}
