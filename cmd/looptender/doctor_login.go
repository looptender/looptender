package main

import (
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/billing"
)

const loginUnverified = "Login status could not be established; the command may be unsupported, failed, timed out, or exceeded its output limit."
const loginFix = "Inspect the selected account through the provider's own status controls (see docs/headless-signin.md for headless sign-in steps). Doctor does not sign in, sign out, or change credentials."
const loginBasisMismatchFix = "Sign in with the intended subscription account (see docs/headless-signin.md) or configure this route as metered (see docs/api-routes.md). Doctor does not sign in, sign out, or change credentials."

const doctorLoginExpiryWarnWindow = 24 * time.Hour

var doctorLoginNow = time.Now

func doctorClaudeLogin(r *doctorReport, id string, raw []byte, cmdErr error) {
	doctorClaudeLoginWithBasis(r, id, raw, cmdErr, billing.Subscription)
}

func doctorClaudeLoginWithBasis(r *doctorReport, id string, raw []byte, cmdErr error, basis billing.Basis) {
	basis = billing.Of(string(basis))
	var result struct {
		LoggedIn       *bool           `json:"loggedIn"`
		AuthMethod     json.RawMessage `json:"authMethod"`
		APIProvider    json.RawMessage `json:"apiProvider"`
		ExpiresAt      json.RawMessage `json:"expiresAt"`
		TokenExpiresAt json.RawMessage `json:"tokenExpiresAt"`
	}
	if json.Unmarshal(raw, &result) == nil && result.LoggedIn != nil {
		method := sanitizeClaudeAuthMethod(parseJSONString(result.AuthMethod))
		if *result.LoggedIn && cmdErr == nil {
			details := claudeLoginDetails(result.AuthMethod, result.APIProvider)
			if exp, ok := parseDoctorExpiry(result.ExpiresAt, result.TokenExpiresAt); ok {
				expText := exp.UTC().Format(time.RFC3339)
				now := doctorLoginNow()
				if !exp.After(now) {
					r.add(id, "warning", "Claude Code reports logged in, but the reported credential expiry has passed ("+formatLoginDetails(append([]string{expText}, details...))+"). Credential validity, model access, and quota were not tested.", loginFix)
					return
				}
				if !exp.After(now.Add(doctorLoginExpiryWarnWindow)) {
					r.add(id, "warning", "Claude Code reports logged in, but the reported credential expires soon ("+formatLoginDetails(append([]string{expText}, details...))+"). Credential validity, model access, and quota were not tested.", loginFix)
					return
				}
				details = append(details, "credential expires: "+expText)
			} else {
				details = append(details, "expiry not reported by CLI")
			}
			if basis == billing.Subscription {
				if isClaudeAPIKeyAuthMethod(method) {
					r.add(id, "warning", "This route is configured for subscription use, while claude auth status --json reports an API-key credential ("+formatLoginDetails(details)+"). Credential validity, model access, and quota were not tested.", loginBasisMismatchFix)
					return
				}
				if method == "none" {
					r.add(id, "warning", "Claude Code reports logged in with credential source: none for this subscription route ("+formatLoginDetails(details)+"). Headless claude -p requires a signed-in subscription (or explicit metered configuration if -p defaults to --bare). Credential validity, model access, and quota were not tested.", loginBasisMismatchFix)
					return
				}
			}
			r.add(id, "ok", "Claude Code reports logged in for this environment and working directory ("+formatLoginDetails(details)+"). Credential validity, model access, and quota were not tested.", "")
			return
		}
		var exitErr *exec.ExitError
		if !*result.LoggedIn && (cmdErr == nil || (errors.As(cmdErr, &exitErr) && exitErr.ExitCode() == 1)) {
			msg := "Claude Code reports not logged in for this environment and working directory."
			if basis == billing.Subscription {
				msg += " Headless claude -p requires a signed-in subscription (or explicit metered configuration if -p defaults to --bare)."
			}
			r.add(id, "warning", msg, loginFix)
			return
		}
	}
	r.add(id, "unavailable", loginUnverified, loginFix)
}

func isClaudeAPIKeyAuthMethod(method string) bool {
	switch method {
	case "api_key", "console", "bedrock", "vertex", "foundry":
		return true
	}
	return false
}

func doctorCodexLogin(r *doctorReport, id string, cmdErr error) {
	if cmdErr == nil {
		r.add(id, "ok", "Codex reports credentials present for this environment and working directory (credential source and expiry are not reported by codex login status). Credential validity, model access, and quota were not tested.", "")
		return
	}
	r.add(id, "unavailable", loginUnverified, loginFix)
}

const antigravityLoginStatusSince = "1.5.28"
const antigravityLoginFix = "Sign in with `agy login` yourself, then run doctor again. Doctor does not sign in, sign out, or change credentials."

func doctorAntigravityLogin(r *doctorReport, id string, cmdErr error) {
	var exitErr *exec.ExitError
	switch {
	case cmdErr == nil:
		r.add(id, "ok", "Antigravity reports signed in for this environment and working directory (`agy login --status` exited 0). Account identity, credential validity, model access, and quota were not tested.", "")
	case errors.As(cmdErr, &exitErr) && exitErr.ExitCode() == 1:
		r.add(id, "warning", "Antigravity reports signed out for this environment and working directory (`agy login --status` exited 1). A turn would fail before reaching the model, and the loop would hold for a person.", antigravityLoginFix)
	default:
		r.add(id, "unavailable", loginUnverified, antigravityLoginFix)
	}
}

func doctorVersionAtLeast(version, floor string) bool {
	have, want := strings.Split(version, "."), strings.Split(floor, ".")
	if len(have) != 3 || len(want) != 3 {
		return false
	}
	for i := range want {
		h, errH := strconv.Atoi(have[i])
		w, errW := strconv.Atoi(want[i])
		if errH != nil || errW != nil || h < 0 {
			return false
		}
		if h != w {
			return h > w
		}
	}
	return true
}

func claudeLoginDetails(authMethodRaw, apiProviderRaw json.RawMessage) []string {
	var details []string
	if method := sanitizeClaudeAuthMethod(parseJSONString(authMethodRaw)); method != "" {
		details = append(details, "credential source: "+method)
	}
	if provider := sanitizeClaudeAPIProvider(parseJSONString(apiProviderRaw)); provider != "" {
		details = append(details, "provider: "+provider)
	}
	return details
}

func formatLoginDetails(details []string) string {
	return strings.Join(details, "; ")
}

func parseJSONString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func sanitizeClaudeAuthMethod(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "claudeai":
		return "claudeai"
	case "console":
		return "console"
	case "oauth":
		return "oauth"
	case "oauth_token", "oauthtoken":
		return "oauth_token"
	case "api_key", "apikey":
		return "api_key"
	case "third_party", "thirdparty":
		return "third_party"
	case "bedrock":
		return "bedrock"
	case "vertex":
		return "vertex"
	case "foundry":
		return "foundry"
	case "none":
		return "none"
	default:
		return ""
	}
}

func sanitizeClaudeAPIProvider(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "firstparty", "first_party":
		return "firstParty"
	case "anthropic":
		return "anthropic"
	case "bedrock":
		return "bedrock"
	case "vertex":
		return "vertex"
	case "foundry":
		return "foundry"
	case "anthropic_aws":
		return "anthropic_aws"
	case "anthropic_google_cloud":
		return "anthropic_google_cloud"
	case "mantle":
		return "mantle"
	default:
		return ""
	}
}

func parseDoctorExpiry(fields ...json.RawMessage) (time.Time, bool) {
	for _, raw := range fields {
		s := parseJSONString(raw)
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
