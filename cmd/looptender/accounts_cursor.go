package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

type cursorLoginReply struct {
	Status          string
	Authenticated   bool
	AccessToken     bool
	RefreshToken    bool
	HasIdentity     bool
	recognizedShape bool
}

func parseCursorLogin(raw []byte) cursorLoginReply {
	var result struct {
		Status          *string `json:"status"`
		IsAuthenticated *bool   `json:"isAuthenticated"`
		HasAccessToken  *bool   `json:"hasAccessToken"`
		HasRefreshToken *bool   `json:"hasRefreshToken"`
		UserInfo        *struct {
			Email  json.RawMessage `json:"email"`
			UserID json.RawMessage `json:"userId"`
		} `json:"userInfo"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Status == nil || result.IsAuthenticated == nil || result.HasAccessToken == nil || result.HasRefreshToken == nil {
		return cursorLoginReply{}
	}
	identity := false
	if result.UserInfo != nil {
		var email string
		var userID json.Number
		identity = (json.Unmarshal(result.UserInfo.Email, &email) == nil && email != "") ||
			(len(result.UserInfo.UserID) > 0 && result.UserInfo.UserID[0] != '"' && json.Unmarshal(result.UserInfo.UserID, &userID) == nil && userID.String() != "")
	}
	return cursorLoginReply{Status: *result.Status, Authenticated: *result.IsAuthenticated, AccessToken: *result.HasAccessToken, RefreshToken: *result.HasRefreshToken, HasIdentity: identity, recognizedShape: true}
}

func (r cursorLoginReply) confirmed() bool {
	return r.recognizedShape && r.Status == "authenticated" && r.Authenticated && r.AccessToken && r.RefreshToken && r.HasIdentity
}

func (r cursorLoginReply) signedOut() bool {
	return r.recognizedShape && r.Status == "unauthenticated" && !r.Authenticated
}

func cursorCredentialVariable(env []string) bool {
	return cursorCredentialVariableForOS(env, runtime.GOOS == "windows")
}

func cursorCredentialVariableForOS(env []string, windows bool) bool {
	var apiKey, authToken string
	for _, pair := range env {
		name, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		same := func(target string) bool {
			if windows {
				return strings.EqualFold(name, target)
			}
			return name == target
		}
		switch {
		case same("CURSOR_API_KEY"):
			apiKey = value
		case same("CURSOR_AUTH_TOKEN"):
			authToken = value
		}
	}
	return apiKey != "" || authToken != ""
}

var accountCursorEvalSymlinks = filepath.EvalSymlinks

var accountCursorLookPath = func(env []string) (string, error) {
	return accountCursorLookPathForOS(env, runtime.GOOS == "windows")
}

func accountCursorLookPathForOS(env []string, windows bool) (string, error) {
	names := []string{"agent"}
	if windows {
		names = []string{"agent.exe", "agent.cmd"}
	}
	return accountLookPathForOS(env, windows, names)
}

func accountLookPathForOS(env []string, windows bool, names []string) (string, error) {
	path := ""
	for _, pair := range env {
		name, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		if name == "PATH" || (windows && strings.EqualFold(name, "PATH")) {
			path = value
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		for _, n := range names {
			candidate := filepath.Join(dir, n)
			st, err := os.Stat(candidate)
			if err != nil || !st.Mode().IsRegular() || (!windows && st.Mode().Perm()&0o111 == 0) {
				continue
			}
			resolved, err := accountCursorEvalSymlinks(candidate)
			if err != nil {
				continue
			}
			return resolved, nil
		}
	}
	return "", exec.ErrNotFound
}

func accountCursorCheck(ctx context.Context, o accounts.Observation, run accountRun, env []string) (accounts.Observation, string) {
	if cursorCredentialVariable(env) {
		o.Reason = "not_checked"
		return o, ""
	}
	cli, err := accountCursorLookPath(env)
	if err != nil {
		o.Reason = "command_unavailable"
		return o, ""
	}
	workdir, err := os.UserHomeDir()
	if err != nil {
		workdir = os.TempDir()
	}
	call := func(args ...string) ([]byte, error) {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return run(c, cli, args, env, workdir)
	}
	callReason := func(err error, otherwise string) string {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return "timeout"
		case errors.Is(err, context.Canceled):
			return "cancelled"
		}
		return otherwise
	}
	raw, err := call("--version")
	v := doctorAgentVersion("cursor", raw)
	if err != nil || v == "" {
		o.Reason = callReason(err, "version_unavailable")
		return o, cli
	}
	o.Version = v[:len("2006.01.02")]
	raw, err = call("status", "--format", "json")
	if err != nil {
		o.Reason = callReason(err, "status_unavailable")
		return o, cli
	}
	switch r := parseCursorLogin(raw); {
	case r.confirmed():
		o.Auth, o.Reason = "reported_present", ""
	case r.signedOut():
		o.Auth, o.Reason = "reported_absent", ""
	case r.recognizedShape:
		o.Reason = "status_unavailable"
	default:
		o.Reason = "schema_unavailable"
	}
	return o, cli
}
