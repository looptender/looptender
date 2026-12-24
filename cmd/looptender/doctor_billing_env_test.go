package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/turnaudit"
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
			doctorBillingEnvironment(&r, "fallback-a", tc.agent, lookup, billingSourceFor(daemonStatus{State: "not_recorded"}))
			var got []string
			for _, c := range r.Checks {
				got = append(got, c.ID)
				routing := strings.HasSuffix(c.ID, ".anthropic_base_url")
				if routing && (c.Status != "ok" || c.Fix != "" || !strings.Contains(c.Message, "subscription is still used")) {
					t.Fatalf("routing notice %s: status %q, fix %q, message %q", c.ID, c.Status, c.Fix, c.Message)
				}
				removed := !routing && !tc.inRoute && tc.agent.Claude != nil
				if removed && (c.Status != "ok" || c.Fix != "" || !strings.Contains(c.Message, "removes it")) {
					t.Fatalf("removed variable %s: status %q, fix %q, message %q", c.ID, c.Status, c.Fix, c.Message)
				}
				if !routing && !removed && (c.Status != "warning" || c.Fix == "") {
					t.Fatalf("check %s: status %q, fix %q", c.ID, c.Status, c.Fix)
				}
				if !routing && !removed && !tc.inRoute && strings.Index(c.Fix, "unsetenv") > strings.Index(c.Fix, "restart supervision") {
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

func TestDoctorReportsTheRemovedBillingVariableWithoutItsValue(t *testing.T) {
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
	if code != 0 || c.Status != "ok" || !strings.Contains(c.Message, "ANTHROPIC_API_KEY") || !strings.Contains(c.Message, "removes it") {
		t.Fatalf("code %d, check %+v", code, c)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), billingStandIn) || strings.Contains(out, billingStandIn) {
		t.Fatal("doctor printed the variable's value")
	}
}

func TestDoctorAndTurnAuditShareTheClaudeBillingList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in claude is a POSIX shell script")
	}
	r := doctorReport{}
	doctorBillingEnvironment(&r, "fallback-a", config.Agent{Adapter: "claude", Claude: &config.Claude{Workdir: "/example/work"}}, func(string) (string, bool) {
		return billingStandIn, true
	}, billingSourceFor(daemonStatus{State: "not_recorded"}))
	warned := map[string]bool{}
	for _, c := range r.Checks {
		if strings.Contains(c.Message, "removes it") {
			warned[strings.ToUpper(strings.TrimPrefix(c.ID, "agent.fallback-a.environment."))] = true
		}
	}
	for _, name := range []string{"CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_MANTLE", "ANTHROPIC_PROFILE"} {
		if !warned[name] {
			t.Fatalf("doctor does not report removing %s", name)
		}
	}
	set := map[string]bool{}
	for name := range warned {
		set[name] = true
	}
	for _, v := range billingenv.Claude {
		set[v.Name] = true
	}
	for _, name := range []string{"ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_POWERSHELL_TOOL", "CODEX_API_KEY", "ANTHROPIC_EXAMPLE_NEW", "CLAUDE_CODE_USE_EXAMPLE", "EXAMPLE_UNRELATED"} {
		set[name] = true
	}
	for name := range set {
		t.Setenv(name, billingStandIn)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncat >/dev/null\nnames=$(env | sed -n 's/^\\([A-Za-z_][A-Za-z0-9_]*\\)=.*/\\1/p' | tr '\\n' ' ')\nprintf '{\"is_error\":false,\"result\":\"%s\",\"total_cost_usd\":0}\\n' \"$names\"\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	reply, err := turnaudit.ClaudeCLI{Model: "example-model"}.Judge(context.Background(), "example system", "example prompt", 0.01)
	if err != nil {
		t.Fatal(err)
	}
	received := map[string]bool{}
	for _, name := range strings.Fields(reply.Text) {
		received[name] = true
	}
	if !received["PATH"] {
		t.Fatal("the stand-in claude reported no environment")
	}
	removed := map[string]bool{}
	for name := range set {
		if !received[name] {
			removed[name] = true
		}
	}
	if !reflect.DeepEqual(warned, removed) {
		t.Fatalf("doctor reports removing %v but the turn audit's claude call did not receive %v", sortedKeys(warned), sortedKeys(removed))
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestInheritedBillingFixPerSystem(t *testing.T) {
	const name = "EXAMPLE_API_KEY"
	posix := []string{"unset " + name, "launchctl unsetenv " + name, "systemctl --user unset-environment " + name}
	for _, goos := range []string{"darwin", "linux"} {
		for _, want := range posix {
			if fix := inheritedFixFor(goos, name); !strings.Contains(fix, want) || strings.Contains(fix, "Remove-Item") {
				t.Errorf("%s: %s", goos, fix)
			}
		}
	}
	fix := inheritedFixFor("windows", name)
	if !strings.Contains(fix, "Remove-Item Env:"+name) {
		t.Error(fix)
	}
	for _, command := range posix {
		if strings.Contains(fix, command) {
			t.Errorf("%q does not exist on Windows: %s", command, fix)
		}
	}
	if inheritedFix(name) != inheritedFixFor(runtime.GOOS, name) {
		t.Error("the fix is not the one for this system")
	}
}
