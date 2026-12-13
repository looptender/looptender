package config

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/billing"
)

const plantedKey = "example-anthropic-key-value-0000"

func loopYAML(adapter, block, extra string) string {
	return `
version: 1
loop:
  name: example-app-release-prep
  state_dir: state
  adapter: ` + adapter + `
` + extra + block + `
  prompt: Continue the loop.
`
}

func TestAgentBilling(t *testing.T) {
	claude := func(env string) string {
		return "  claude:\n    workdir: /private/example/app\n" + env
	}
	accountDir := "    env: {CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}\n"
	for _, tc := range []struct {
		name    string
		src     string
		refused string
		want    billing.Basis
	}{
		{"default is subscription", loopYAML("claude", claude(""), ""), "", billing.Subscription},
		{"explicit subscription", loopYAML("claude", claude(""), "  billing: subscription\n"), "", billing.Subscription},
		{"metered with its own account directory", loopYAML("claude", claude(accountDir), "  billing: metered\n"), "", billing.Metered},
		{"local with its own account directory", loopYAML("claude", claude(accountDir), "  billing: local\n"), "", billing.Local},
		{"metered on the default login", loopYAML("claude", claude(""), "  billing: metered\n"), "needs the route's own account directory", ""},
		{"unknown basis", loopYAML("claude", claude(""), "  billing: api\n"), "billing must be subscription, metered or local", ""},
		{"metered on codex", loopYAML("codex", "  codex:\n    workdir: /private/example/app\n", "  billing: metered\n"), "applies only to a headless Claude Code route", ""},
		{"local on a conversation", loopYAML("bb", "  bb:\n    thread: thr_example123\n", "  billing: local\n"), "applies only to a headless Claude Code route", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tc.src))
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("err %v, want %q", err, tc.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Loop.BillingBasis(); got != tc.want {
				t.Fatalf("basis %s, want %s", got, tc.want)
			}
		})
	}
}

func TestKeyShapedEnvRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		src   string
		names []string
	}{
		{"claude api key", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {ANTHROPIC_API_KEY: "+plantedKey+"}\n", ""), []string{"ANTHROPIC_API_KEY"}},
		{"claude auth token", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {ANTHROPIC_AUTH_TOKEN: "+plantedKey+"}\n", ""), []string{"ANTHROPIC_AUTH_TOKEN"}},
		{"codex keys", loopYAML("codex", "  codex:\n    workdir: /private/example/app\n    env: {CODEX_API_KEY: "+plantedKey+", OPENAI_API_KEY: "+plantedKey+"}\n", ""), []string{"CODEX_API_KEY", "OPENAI_API_KEY"}},
		{"any name ending in _API_KEY", loopYAML("process", "  process:\n    status_command: [/private/example/status]\n    resume_command: [/private/example/resume]\n    env: {EXAMPLE_GATEWAY_API_KEY: "+plantedKey+"}\n", ""), []string{"EXAMPLE_GATEWAY_API_KEY"}},
		{"grok key", loopYAML("cursor", "  cursor:\n    workdir: /private/example/app\n    env: {XAI_API_KEY: "+plantedKey+"}\n", ""), []string{"XAI_API_KEY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.src))
			if err == nil {
				t.Fatal("a key-shaped variable in env was accepted")
			}
			for _, n := range tc.names {
				if !strings.Contains(err.Error(), n+" holds a key") {
					t.Fatalf("error does not name %s: %v", n, err)
				}
			}
			if strings.Contains(err.Error(), plantedKey) {
				t.Fatal("the error printed the value")
			}
		})
	}
	ok := loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {ANTHROPIC_BASE_URL: \"https://gateway.example.com\", CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}\n", "")
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatalf("a base URL and an account directory are not keys: %v", err)
	}
}

func TestKeyShapedEnvRefusedInFallbacks(t *testing.T) {
	src := `version: 1
candidates:
  - id: example-gateway
    provider: claude-code
    adapter: claude
    claude:
      workdir: /private/example/app
      env: {OPENROUTER_API_KEY: ` + plantedKey + `}
`
	_, err := ParseFallbacks([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "OPENROUTER_API_KEY holds a key") || strings.Contains(err.Error(), plantedKey) {
		t.Fatalf("err %v", err)
	}
}

func TestRouteBilling(t *testing.T) {
	route := func(extra string) string {
		return `version: 1
routes:
  - id: example-gateway
    provider: claude-code
    model: example-model
    group: example-gateway
    enter: headless
` + extra
	}
	for _, tc := range []struct {
		name    string
		src     string
		refused string
	}{
		{"subscription by default", route(""), ""},
		{"metered with an account directory", route("    billing: metered\n    account_dir: /private/example/accounts/example-gateway\n"), ""},
		{"local with an account directory", route("    billing: local\n    account_dir: /private/example/accounts/example-local\n"), ""},
		{"metered without an account directory", route("    billing: metered\n"), "needs account_dir"},
		{"unknown basis", route("    billing: prepaid\n"), "billing must be subscription, metered or local"},
		{"metered codex", strings.Replace(route("    billing: metered\n    account_dir: /private/example/codex-home\n"), "provider: claude-code", "provider: codex", 1), "headless claude-code route"},
		{"metered conversation", strings.Replace(route("    billing: metered\n"), "enter: headless", "enter: same_conversation", 1), "headless claude-code route"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseRoutes([]byte(tc.src))
			if tc.refused == "" && err != nil {
				t.Fatal(err)
			}
			if tc.refused != "" && (err == nil || !strings.Contains(err.Error(), tc.refused)) {
				t.Fatalf("err %v, want %q", err, tc.refused)
			}
		})
	}
}

func TestResolvedRouteCarriesBilling(t *testing.T) {
	r, err := ParseRoutes([]byte(`version: 1
routes:
  - id: never-seen-gateway
    provider: claude-code
    model: example-model
    group: never-seen-gateway
    enter: headless
    billing: metered
    account_dir: /private/example/accounts/never-seen-gateway
  - id: example-local
    provider: claude-code
    model: example-open-model
    group: example-local
    enter: headless
    billing: local
    account_dir: /private/example/accounts/example-local
`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte(loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    model: example-model\n", "  group: example-subscription\n")))
	if err != nil {
		t.Fatal(err)
	}
	fb, skipped := r.Resolve(cfg.Loop)
	if len(skipped) != 1 || skipped[0].ID != "never-seen-gateway" || skipped[0].Reason != MeteredNotAllowed {
		t.Fatalf("skipped %+v", skipped)
	}
	if fb == nil || len(fb.Candidates) != 1 {
		t.Fatal("the local route was not resolved")
	}
	c := fb.Candidates[0]
	if c.BillingBasis() != billing.Local || c.Claude.Env["CLAUDE_CONFIG_DIR"] != "/private/example/accounts/example-local" {
		t.Fatalf("candidate %+v", c.Agent)
	}
	back, ok := RouteOf(cfg.Loop, c)
	if !ok || back.Billing != "local" {
		t.Fatalf("route %+v", back)
	}
}

func TestMeteredFallbackCandidateWaitsForAnAllowance(t *testing.T) {
	src := func(basis string) string {
		return `version: 1
candidates:
  - id: example-gateway
    provider: claude-code
    adapter: claude
    billing: ` + basis + `
    claude:
      workdir: /private/example/app
      env: {CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}
`
	}
	if _, err := ParseFallbacks([]byte(src("metered"))); err == nil || !strings.Contains(err.Error(), "metered_not_allowed") {
		t.Fatalf("err %v", err)
	}
	if _, err := ParseFallbacks([]byte(src("local"))); err != nil {
		t.Fatal(err)
	}
}
