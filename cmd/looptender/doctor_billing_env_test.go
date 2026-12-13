package main

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const billingStandIn = "stand-in-billing-value-0000"

func TestDoctorBillingEnvironment(t *testing.T) {
	claude := func(env map[string]string) config.Agent {
		return config.Agent{Adapter: "claude", Claude: &config.Claude{Workdir: "/example/work", Env: env}}
	}
	codex := func(env map[string]string) config.Agent {
		return config.Agent{Adapter: "codex", Codex: &config.Codex{Workdir: "/example/work", Env: env}}
	}
	for _, tc := range []struct {
		name    string
		agent   config.Agent
		environ map[string]string
		want    []string
		inRoute bool
	}{
		{"claude, nothing set", claude(nil), nil, nil, false},
		{"claude, inherited api key", claude(nil), map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, []string{"agent.fallback-a.environment.anthropic_api_key"}, false},
		{"claude, inherited token and base url", claude(nil), map[string]string{"ANTHROPIC_AUTH_TOKEN": billingStandIn, "ANTHROPIC_BASE_URL": "https://gateway.example.com"}, []string{"agent.fallback-a.environment.anthropic_auth_token", "agent.fallback-a.environment.anthropic_base_url"}, false},
		{"claude, inherited cloud switches", claude(nil), map[string]string{"CLAUDE_CODE_USE_BEDROCK": "1", "CLAUDE_CODE_USE_VERTEX": "1", "CLAUDE_CODE_USE_FOUNDRY": "1"}, []string{"agent.fallback-a.environment.claude_code_use_bedrock", "agent.fallback-a.environment.claude_code_use_vertex", "agent.fallback-a.environment.claude_code_use_foundry"}, false},
		{"claude, newer provider switches and profile", claude(nil), map[string]string{"CLAUDE_CODE_USE_ANTHROPIC_AWS": "1", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD": "1", "CLAUDE_CODE_USE_MANTLE": "1", "ANTHROPIC_PROFILE": "example-profile"}, []string{"agent.fallback-a.environment.claude_code_use_anthropic_aws", "agent.fallback-a.environment.claude_code_use_anthropic_google_cloud", "agent.fallback-a.environment.claude_code_use_mantle", "agent.fallback-a.environment.anthropic_profile"}, false},
		{"claude, switch set to zero is still reported", claude(nil), map[string]string{"CLAUDE_CODE_USE_BEDROCK": "0"}, []string{"agent.fallback-a.environment.claude_code_use_bedrock"}, false},
		{"claude, route env sets base url", claude(map[string]string{"ANTHROPIC_BASE_URL": "https://gateway.example.com"}), nil, []string{"agent.fallback-a.environment.anthropic_base_url"}, true},
		{"claude, inherited empty value", claude(nil), map[string]string{"ANTHROPIC_API_KEY": "  "}, nil, false},
		{"claude, route env blanks inherited key", claude(map[string]string{"ANTHROPIC_API_KEY": ""}), map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, nil, false},
		{"claude, route env sets key", claude(map[string]string{"ANTHROPIC_API_KEY": billingStandIn}), nil, []string{"agent.fallback-a.environment.anthropic_api_key"}, true},
		{"claude, subscription token is not a key", claude(nil), map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": billingStandIn}, nil, false},
		{"codex, inherited codex key", codex(nil), map[string]string{"CODEX_API_KEY": billingStandIn}, []string{"agent.fallback-a.environment.codex_api_key"}, false},
		{"codex, anthropic key ignored", codex(nil), map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, nil, false},
		{"codex, route env sets key", codex(map[string]string{"CODEX_API_KEY": billingStandIn}), nil, []string{"agent.fallback-a.environment.codex_api_key"}, true},
		{"bb route not checked", config.Agent{Adapter: "bb", BB: &config.BB{Thread: "thr_example1"}}, map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := doctorReport{}
			lookup := func(name string) (string, bool) {
				v, ok := tc.environ[name]
				return v, ok
			}
			doctorBillingEnvironment(&r, "fallback-a", tc.agent, lookup)
			var got []string
			for _, c := range r.Checks {
				got = append(got, c.ID)
				routing := strings.HasSuffix(c.ID, ".anthropic_base_url")
				if routing && (c.Status != "ok" || c.Fix != "" || !strings.Contains(c.Message, "subscription is still used")) {
					t.Fatalf("routing notice %s: status %q, fix %q, message %q", c.ID, c.Status, c.Fix, c.Message)
				}
				if !routing && (c.Status != "warning" || c.Fix == "") {
					t.Fatalf("check %s: status %q, fix %q", c.ID, c.Status, c.Fix)
				}
				if !routing && !tc.inRoute && strings.Index(c.Fix, "unsetenv") > strings.Index(c.Fix, "restart supervision") {
					t.Fatalf("fix restarts before the service step: %s", c.Fix)
				}
				if strings.Contains(c.Message, "route's env") != tc.inRoute {
					t.Fatalf("check %s names the wrong source: %s", c.ID, c.Message)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("checks %v, want %v", got, tc.want)
			}
			b, _ := json.Marshal(r)
			for _, leak := range []string{billingStandIn, "gateway.example.com", "stand-in", "example-profile"} {
				if strings.Contains(string(b), leak) {
					t.Fatalf("report contains a value: %s", b)
				}
			}
		})
	}
}

func TestDoctorWarnsOfInheritedBillingVariableWithoutItsValue(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", billingStandIn)
	f := newDoctorFixture(t)
	delete(f.loop, "bb")
	f.loop["adapter"], f.loop["provider"] = "claude", "claude"
	f.loop["claude"] = map[string]any{"cli": f.executable, "workdir": f.root}
	f.save(t)
	code, r, out := f.run(t, func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
		t.Fatal("offline doctor ran a command")
		return nil, nil
	}, "--offline")
	c := doctorCheckByID(t, r, "agent.primary.environment.anthropic_api_key")
	if code != 0 || c.Status != "warning" || !strings.Contains(c.Message, "ANTHROPIC_API_KEY") {
		t.Fatalf("code %d, check %+v", code, c)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), billingStandIn) || strings.Contains(out, billingStandIn) {
		t.Fatal("doctor printed the variable's value")
	}
}
