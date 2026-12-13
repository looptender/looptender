package runner

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/config"
)

const plantedKey = "example-anthropic-key-value-0000"

func TestClaudeTurnDropsInheritedBillingVariables(t *testing.T) {
	for _, v := range billingenv.Claude {
		t.Setenv(v.Name, plantedKey)
	}
	t.Setenv("CODEX_API_KEY", plantedKey)
	t.Setenv("EXAMPLE_UNRELATED", "kept")
	for _, basis := range []string{"", "subscription", "metered", "local"} {
		t.Run("billing "+basis, func(t *testing.T) {
			set, ok := claudeSettings(config.Agent{Adapter: "claude", Billing: basis, Claude: &config.Claude{Workdir: "/private/example/app", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/private/example/accounts/example-gateway", "CLAUDE_CODE_USE_BEDROCK": "configured"}}})
			if !ok {
				t.Fatal("settings")
			}
			cmd, err := wrapperCommand([]string{"claude"}, ".", "/fictional/dir", withUnset(envList(set.Env), set.Unset), "")
			if err != nil {
				t.Fatal(err)
			}
			have := map[string]string{}
			for _, kv := range cmd.Env {
				name, value, _ := strings.Cut(kv, "=")
				if _, dup := have[name]; dup {
					t.Fatalf("%s twice", name)
				}
				have[name] = value
			}
			for _, v := range billingenv.Claude {
				switch {
				case v.Name == "CLAUDE_CODE_USE_BEDROCK":
					if have[v.Name] != "configured" {
						t.Errorf("the route's own setting of %s was not kept", v.Name)
					}
				case v.Routing:
					if have[v.Name] != plantedKey {
						t.Errorf("routing variable %s was removed", v.Name)
					}
				default:
					if _, ok := have[v.Name]; ok {
						t.Errorf("inherited %s reached the turn", v.Name)
					}
				}
			}
			if have["EXAMPLE_UNRELATED"] != "kept" || have["CODEX_API_KEY"] != plantedKey {
				t.Error("unrelated variables were removed")
			}
			if _, ok := have[envTurnUnset]; ok {
				t.Error("the removal list reached the turn")
			}
		})
	}
}

func TestCodexTurnKeepsItsInheritedEnvironment(t *testing.T) {
	set, ok := codexSettings(config.Agent{Adapter: "codex", Codex: &config.Codex{Workdir: "/private/example/app"}})
	if !ok || len(set.Unset) != 0 {
		t.Fatalf("codex settings remove %v", set.Unset)
	}
}

func TestTurnChildNeverSeesTheRemovalList(t *testing.T) {
	t.Setenv(envTurnUnset, "ANTHROPIC_API_KEY")
	for _, kv := range turnChildEnv() {
		if strings.HasPrefix(strings.ToUpper(kv), envTurnUnset+"=") {
			t.Fatal("the removal list reached the agent")
		}
	}
}
