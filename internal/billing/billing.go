package billing

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/billingenv"
)

type Basis string

const (
	Subscription Basis = "subscription"
	Metered      Basis = "metered"
	Local        Basis = "local"
)

func Valid(s string) bool {
	switch Basis(s) {
	case "", Subscription, Metered, Local:
		return true
	}
	return false
}

func Of(s string) Basis {
	if s == "" {
		return Subscription
	}
	return Basis(s)
}

func (b Basis) API() bool { return b == Metered || b == Local }

var keyNames = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY", "XAI_API_KEY", "OPENROUTER_API_KEY",
	"CLAUDE_CODE_OAUTH_TOKEN", "CURSOR_AUTH_TOKEN", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_BEARER_TOKEN_BEDROCK"}

func KeyShaped(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	for _, n := range keyNames {
		if upper == n {
			return true
		}
	}
	return strings.HasSuffix(upper, "_API_KEY")
}

func CredentialLike(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	if KeyShaped(upper) {
		return false
	}
	for _, suffix := range []string{"_TOKEN", "_KEY", "_SECRET"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	return false
}

func CredentialLikeNames(env map[string]string) []string {
	var out []string
	for name := range env {
		if CredentialLike(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func KeyShapedNames(env map[string]string) []string {
	var out []string
	for name := range env {
		if KeyShaped(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

const BaseURLName = "ANTHROPIC_BASE_URL"

const HelperName = "apiKeyHelper"

const FirstPartyName = "_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL"

type RouterFront int

const (
	NotRouterFront RouterFront = iota
	IsRouterFront
	RouterStateUnread
)

type ClaudeSettings struct {
	Helper     bool
	KeyNames   []string
	BaseURL    string
	FirstParty bool
	Router     RouterFront
}

func (s ClaudeSettings) MayBeRouterFront() bool {
	if s.Helper || len(s.KeyNames) > 0 || s.BaseURL == "" {
		return false
	}
	u, err := url.Parse(s.BaseURL)
	return err == nil && Loopback(strings.TrimSuffix(strings.ToLower(u.Hostname()), "."))
}

var ErrSettings = errors.New("settings.json is not a JSON object")

const MaxSettingsBytes = 1 << 20

func ReadClaudeSettings(r io.Reader) (ClaudeSettings, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxSettingsBytes+1))
	if err != nil {
		return ClaudeSettings{}, err
	}
	if len(raw) > MaxSettingsBytes {
		return ClaudeSettings{}, ErrSettings
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil || top == nil {
		return ClaudeSettings{}, ErrSettings
	}
	var s ClaudeSettings
	if v, ok := top[HelperName]; ok && !emptyJSON(v) {
		s.Helper = true
	}
	envRaw, ok := top["env"]
	if !ok || emptyJSON(envRaw) {
		return s, nil
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(envRaw, &env) != nil {
		return ClaudeSettings{}, ErrSettings
	}
	for name, v := range env {
		if emptyJSON(v) {
			continue
		}
		switch {
		case name == FirstPartyName:
			s.FirstParty = trueLike(v)
		case name == BaseURLName:
			var u string
			if json.Unmarshal(v, &u) != nil {
				return ClaudeSettings{}, ErrSettings
			}
			s.BaseURL = strings.TrimSpace(u)
		case claudeKeyName(name):
			s.KeyNames = append(s.KeyNames, name)
		}
	}
	sort.Strings(s.KeyNames)
	return s, nil
}

func trueLike(v json.RawMessage) bool {
	var b bool
	if json.Unmarshal(v, &b) == nil {
		return b
	}
	var n float64
	if json.Unmarshal(v, &n) == nil {
		return n == 1
	}
	var str string
	if json.Unmarshal(v, &str) != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(str)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func claudeKeyName(name string) bool {
	for _, v := range billingenv.Claude {
		if v.Name == name && !v.Routing {
			return true
		}
	}
	return false
}

func emptyJSON(v json.RawMessage) bool {
	t := bytes.TrimSpace(v)
	return len(t) == 0 || bytes.Equal(t, []byte("null")) || bytes.Equal(t, []byte(`""`))
}

type Derived struct {
	Basis             Basis
	Host              string
	Reason            string
	RouterStateUnread bool
}

var ErrBaseURL = errors.New("ANTHROPIC_BASE_URL is not an http or https URL with a host")

func Derive(s ClaudeSettings) (Derived, error) {
	host := ""
	loopback := false
	if s.BaseURL != "" {
		u, err := url.Parse(s.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return Derived{}, ErrBaseURL
		}
		host = strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		loopback = Loopback(host)
	}
	keyed := s.Helper || len(s.KeyNames) > 0
	switch {
	case loopback && !keyed && s.Router == IsRouterFront:
		return Derived{Basis: Subscription, Host: host, Reason: "its base URL is the front the account router recorded for this account directory, and it sets no key or helper, so the signed-in subscription is used"}, nil
	case loopback && !keyed && s.Router == RouterStateUnread && s.FirstParty:
		return Derived{Basis: Subscription, Host: host, RouterStateUnread: true, Reason: "the account router's state could not be read, so its loopback base URL marked first-party (" + FirstPartyName + ") with no key or helper is taken to be the router's front"}, nil
	case loopback:
		return Derived{Basis: Local, Host: host, Reason: "its base URL is a loopback address"}, nil
	case keyed && host != "":
		return Derived{Basis: Metered, Host: host, Reason: "it sets " + keySourceText(s) + " and its base URL is not a loopback address"}, nil
	case keyed:
		return Derived{Basis: Metered, Reason: "it sets " + keySourceText(s) + " with no base URL, so requests go to the provider's own API"}, nil
	case host != "":
		return Derived{Basis: Subscription, Host: host, Reason: "it sets a base URL but no key or helper, so the signed-in subscription is used"}, nil
	}
	return Derived{Basis: Subscription, Reason: "it sets no key, helper or base URL"}, nil
}

func keySourceText(s ClaudeSettings) string {
	var parts []string
	if s.Helper {
		parts = append(parts, HelperName)
	}
	parts = append(parts, s.KeyNames...)
	return strings.Join(parts, ", ")
}

func Loopback(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

type Check struct {
	Declared Basis
	Derived  Derived
	Problem  string
}

func (c Check) Refused() bool { return c.Problem != "" }

func CrossCheck(declared Basis, s ClaudeSettings, routeBaseURL string) Check {
	c := Check{Declared: declared}
	routeBaseURL = strings.TrimSpace(routeBaseURL)
	if routeBaseURL != "" {
		if s.BaseURL != "" && s.BaseURL != routeBaseURL {
			c.Problem = BaseURLName + " is set both in the route's env and in the account directory's settings.json, to different values; set it in one place"
			return c
		}
		s.BaseURL = routeBaseURL
	}
	d, err := Derive(s)
	if err != nil {
		c.Problem = err.Error()
		return c
	}
	c.Derived = d
	if !Allowed(declared, d.Basis) {
		c.Problem = "declared billing " + string(declared) + ", but the account directory is " + string(d.Basis) + ": " + d.Reason
	}
	return c
}

func Allowed(declared, derived Basis) bool { return declared == derived || declared == Metered }
