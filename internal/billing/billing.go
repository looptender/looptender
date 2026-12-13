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

var keyNames = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY", "XAI_API_KEY", "OPENROUTER_API_KEY"}

func KeyShaped(name string) bool {
	upper := strings.ToUpper(name)
	for _, n := range keyNames {
		if upper == n {
			return true
		}
	}
	return strings.HasSuffix(upper, "_API_KEY")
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

type ClaudeSettings struct {
	Helper   bool
	KeyNames []string
	BaseURL  string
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

func claudeKeyName(name string) bool {
	if KeyShaped(name) {
		return true
	}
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
	Basis  Basis
	Host   string
	Reason string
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
		host = strings.ToLower(u.Hostname())
		loopback = Loopback(host)
	}
	keyed := s.Helper || len(s.KeyNames) > 0
	switch {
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
	if d.Basis != declared {
		c.Problem = "declared billing " + string(declared) + ", but the account directory is " + string(d.Basis) + ": " + d.Reason
	}
	return c
}
