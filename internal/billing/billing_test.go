package billing

import (
	"fmt"
	"strings"
	"testing"
)

const plantedKey = "example-anthropic-key-value-0000"

func TestKeyShaped(t *testing.T) {
	for name, want := range map[string]bool{
		"ANTHROPIC_API_KEY":        true,
		"ANTHROPIC_AUTH_TOKEN":     true,
		"OPENAI_API_KEY":           true,
		"CODEX_API_KEY":            true,
		"XAI_API_KEY":              true,
		"OPENROUTER_API_KEY":       true,
		"EXAMPLE_GATEWAY_API_KEY":  true,
		"example_gateway_api_key":  true,
		"ANTHROPIC_BASE_URL":       false,
		"CLAUDE_CONFIG_DIR":        false,
		"CLAUDE_CODE_OAUTH_TOKEN":  true,
		"AWS_SECRET_ACCESS_KEY":    true,
		"AWS_SESSION_TOKEN":        true,
		"AWS_BEARER_TOKEN_BEDROCK": true,
		"CURSOR_AUTH_TOKEN":        true,
		"ANTHROPIC_API_KEY ":       true,
		" ANTHROPIC_API_KEY":       true,
		"EXAMPLE_ACCESS_TOKEN":     false,
		"EXAMPLE_API_KEYRING":      false,
		"PATH":                     false,
	} {
		if got := KeyShaped(name); got != want {
			t.Errorf("KeyShaped(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCredentialLike(t *testing.T) {
	for name, want := range map[string]bool{
		"EXAMPLE_ACCESS_TOKEN": true, "EXAMPLE_SIGNING_KEY": true, "EXAMPLE_CLIENT_SECRET": true, "example_token ": true,
		"ANTHROPIC_API_KEY": false, "CLAUDE_CODE_OAUTH_TOKEN": false, "CLAUDE_CONFIG_DIR": false, "EXAMPLE_KEYRING": false,
	} {
		if CredentialLike(name) != want {
			t.Errorf("CredentialLike(%q) = %v", name, !want)
		}
	}
}

func TestBasis(t *testing.T) {
	for s, want := range map[string]bool{"": true, "subscription": true, "metered": true, "local": true, "Metered": false, "api": false} {
		if Valid(s) != want {
			t.Errorf("Valid(%q) = %v", s, !want)
		}
	}
	if Of("") != Subscription || Of("local") != Local || Subscription.API() || !Metered.API() || !Local.API() {
		t.Fatal("basis defaults")
	}
}

func TestReadClaudeSettingsKeepsNamesOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want ClaudeSettings
		err  bool
	}{
		{"empty object", `{}`, ClaudeSettings{}, false},
		{"helper", `{"apiKeyHelper":"/private/example/print-key example-gateway"}`, ClaudeSettings{Helper: true}, false},
		{"blank helper", `{"apiKeyHelper":""}`, ClaudeSettings{}, false},
		{"key in env", `{"env":{"ANTHROPIC_AUTH_TOKEN":"` + plantedKey + `","ANTHROPIC_BASE_URL":"https://gateway.example.com/api"}}`, ClaudeSettings{KeyNames: []string{"ANTHROPIC_AUTH_TOKEN"}, BaseURL: "https://gateway.example.com/api"}, false},
		{"blanked api key is not a key", `{"env":{"ANTHROPIC_API_KEY":"","ANTHROPIC_AUTH_TOKEN":"` + plantedKey + `"}}`, ClaudeSettings{KeyNames: []string{"ANTHROPIC_AUTH_TOKEN"}}, false},
		{"provider switch counts", `{"env":{"CLAUDE_CODE_USE_BEDROCK":"1"}}`, ClaudeSettings{KeyNames: []string{"CLAUDE_CODE_USE_BEDROCK"}}, false},
		{"other env ignored", `{"env":{"EXAMPLE_SETTING":"1","ANTHROPIC_MODEL":"example-model"}}`, ClaudeSettings{}, false},
		{"a subscription token is not a billing key", `{"env":{"CLAUDE_CODE_OAUTH_TOKEN":"` + plantedKey + `"}}`, ClaudeSettings{}, false},
		{"first-party marker", `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:43123","_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"1"}}`, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", FirstParty: true}, false},
		{"first-party marker true", `{"env":{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"TRUE"}}`, ClaudeSettings{FirstParty: true}, false},
		{"first-party marker JSON true", `{"env":{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":true}}`, ClaudeSettings{FirstParty: true}, false},
		{"first-party marker 0 does not count", `{"env":{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"0"}}`, ClaudeSettings{}, false},
		{"first-party marker false does not count", `{"env":{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"false"}}`, ClaudeSettings{}, false},
		{"first-party marker other text does not count", `{"env":{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"maybe"}}`, ClaudeSettings{}, false},
		{"not an object", `[]`, ClaudeSettings{}, true},
		{"env not an object", `{"env":"x"}`, ClaudeSettings{}, true},
		{"base url not a string", `{"env":{"ANTHROPIC_BASE_URL":1}}`, ClaudeSettings{}, true},
		{"invalid", `{`, ClaudeSettings{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ReadClaudeSettings(strings.NewReader(tc.raw))
			if (err != nil) != tc.err {
				t.Fatalf("err %v", err)
			}
			if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if strings.Contains(fmt.Sprintf("%#v %v", got, err), plantedKey) {
				t.Fatal("the key value was kept")
			}
		})
	}
}

func TestReadClaudeSettingsRefusesLargeFiles(t *testing.T) {
	raw := `{"apiKeyHelper":"/private/example/print-key"}` + strings.Repeat(" ", MaxSettingsBytes)
	if _, err := ReadClaudeSettings(strings.NewReader(raw)); err == nil {
		t.Fatal("a file over the limit was read")
	}
}

func TestLoopback(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST": true, "localhost.": true, "models.localhost": true,
		"127.0.0.1": true, "127.10.0.3": true, "::1": true, "[::1]": true,
		"localhost.example.com": false, "0.0.0.0": false, "192.0.2.10": false, "gateway.example.com": false, "example-local": false,
	} {
		if Loopback(host) != want {
			t.Errorf("Loopback(%q) = %v", host, !want)
		}
	}
}

func TestCrossCheck(t *testing.T) {
	helper := ClaudeSettings{Helper: true}
	token := ClaudeSettings{KeyNames: []string{"ANTHROPIC_AUTH_TOKEN"}}
	with := func(s ClaudeSettings, url string) ClaudeSettings { s.BaseURL = url; return s }
	for _, tc := range []struct {
		name     string
		declared Basis
		settings ClaudeSettings
		routeURL string
		want     Basis
		host     string
		refused  bool
	}{
		{"plain login", Subscription, ClaudeSettings{}, "", Subscription, "", false},
		{"plain login declared metered is stricter and allowed", Metered, ClaudeSettings{}, "", Subscription, "", false},
		{"plain login declared local", Local, ClaudeSettings{}, "", Subscription, "", true},
		{"paid proxy on loopback declared metered", Metered, with(helper, "http://127.0.0.1:4000"), "", Local, "127.0.0.1", false},
		{"trailing dot is not shown", Local, with(ClaudeSettings{}, "http://localhost.:11434"), "", Local, "localhost", false},
		{"account router's recorded front keeps the subscription", Subscription, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", FirstParty: true, Router: IsRouterFront}, "", Subscription, "127.0.0.1", false},
		{"first-party marker that is not the router's front is local", Subscription, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", FirstParty: true}, "", Local, "127.0.0.1", true},
		{"first-party marker with the router's state unread is taken as the front", Subscription, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", FirstParty: true, Router: RouterStateUnread}, "", Subscription, "127.0.0.1", false},
		{"unread router state without the marker is local", Subscription, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", Router: RouterStateUnread}, "", Local, "127.0.0.1", true},
		{"recorded front with a helper is local", Subscription, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", Helper: true, Router: IsRouterFront}, "", Local, "127.0.0.1", true},
		{"paid proxy on the router's front may be declared metered", Metered, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", Router: IsRouterFront}, "", Subscription, "127.0.0.1", false},
		{"first-party loopback with a key is local", Subscription, ClaudeSettings{BaseURL: "http://127.0.0.1:43123", FirstParty: true, Helper: true}, "", Local, "127.0.0.1", true},
		{"remote key declared subscription", Subscription, with(token, "https://gateway.example.com"), "", Metered, "gateway.example.com", true},
		{"helper, provider's own API", Metered, helper, "", Metered, "", false},
		{"helper, provider's own API, declared subscription", Subscription, helper, "", Metered, "", true},
		{"documented gateway", Metered, with(token, "https://gateway.example.com/api"), "", Metered, "gateway.example.com", false},
		{"never-seen gateway, added by configuration alone", Metered, with(helper, "https://never-seen-gateway.example.net/anthropic"), "", Metered, "never-seen-gateway.example.net", false},
		{"never-seen gateway declared local", Local, with(helper, "https://never-seen-gateway.example.net/anthropic"), "", Metered, "never-seen-gateway.example.net", true},
		{"self-hosted on another machine is not local", Local, with(token, "http://192.0.2.10:8000"), "", Metered, "192.0.2.10", true},
		{"local model server with a placeholder token", Local, with(token, "http://localhost:11434"), "", Local, "localhost", false},
		{"local model server with no key", Local, with(ClaudeSettings{}, "http://127.0.0.1:1234"), "", Local, "127.0.0.1", false},
		{"local declared subscription", Subscription, with(ClaudeSettings{}, "http://[::1]:8000"), "", Local, "::1", true},
		{"base url without a key keeps the subscription", Subscription, with(ClaudeSettings{}, "https://gateway.example.com"), "", Subscription, "gateway.example.com", false},
		{"route env supplies the base url", Metered, helper, "https://gateway.example.com", Metered, "gateway.example.com", false},
		{"route env and settings agree", Metered, with(helper, "https://gateway.example.com"), "https://gateway.example.com", Metered, "gateway.example.com", false},
		{"route env and settings disagree", Metered, with(helper, "https://gateway.example.com"), "http://localhost:11434", "", "", true},
		{"base url not a url", Metered, with(helper, "gateway.example.com"), "", "", "", true},
		{"base url with another scheme", Metered, with(helper, "ftp://gateway.example.com"), "", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := CrossCheck(tc.declared, tc.settings, tc.routeURL)
			if c.Refused() != tc.refused {
				t.Fatalf("refused %v (%s), want %v", c.Refused(), c.Problem, tc.refused)
			}
			if c.Derived.Basis != tc.want || c.Derived.Host != tc.host {
				t.Fatalf("derived %+v, want %s via %q", c.Derived, tc.want, tc.host)
			}
		})
	}
}
