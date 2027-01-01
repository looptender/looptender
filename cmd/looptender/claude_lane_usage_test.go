package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

func TestClaudeLaneUsageRequiresAnExistingGrant(t *testing.T) {
	for _, scenario := range []string{"on", "off", "not bound", "wrong platform", "wrong folder", "other executable", "changed binding", "partial", "revoked", "other login"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			for _, name := range accounts.LoginSelectors("claude-code", accounts.EnvironmentNames(os.Environ())) {
				t.Setenv(name, "")
			}
			dir, e := accountFixture(t, "claude-code")
			if scenario != "off" {
				enableUsageFixture(t, dir, e, time.Now())
			}
			a := config.Agent{Adapter: "claude", Provider: "claude-code", Account: e.ID, Claude: &config.Claude{CLI: e.CLI, Model: "claude-opus-4"}}
			switch scenario {
			case "not bound":
				a.Account = ""
			case "wrong folder":
				a.Claude.Env = map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()}
			case "other executable":
				a.Claude.CLI = "different"
			case "other login":
				a.Claude.Env = map[string]string{"ANTHROPIC_API_KEY": "fictional"}
			case "changed binding":
				if err := os.WriteFile(e.CLI, []byte("changed"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			revoke := func() {
				if err := accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error { f.Entries = []accounts.UsagePoll{}; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			reader := claudeLaneReader{dir: dir, supported: scenario != "wrong platform", read: func(_ context.Context, cli string, env []string, wd string) ([]byte, error) {
				calls++
				if cli != e.CLI || wd != e.Workdir {
					t.Fatal("wrong selection")
				}
				if scenario == "revoked" {
					revoke()
				}
				if scenario == "partial" {
					return []byte(`{"rate_limits_available":true,"rate_limits":{"seven_day":{"utilization":3},"limits":[{"kind":"unknown","group":"weekly","percent":10}]}}`), nil
				}
				return []byte(`{"rate_limits_available":true,"rate_limits":{"future":true,"five_hour":null,"seven_day":{"utilization":4,"resets_at":"2030-01-02T00:00:00Z"},"limits":[{"kind":"weekly_scoped","group":"weekly","percent":100,"resets_at":"2030-01-02T00:00:00Z","scope":{"model":{"display_name":"Fable"}}}]}}`), nil
			}}
			u := reader.ReadClaudeLaneUsage(t.Context(), a)
			if scenario == "on" {
				if calls != 1 || len(u.Windows) != 2 || u.Windows[1].Model != "Fable" || u.Windows[1].UsedPercent != 100 || !u.Current(a) {
					t.Fatal("missing reading")
				}
				other := *a.Claude
				other.Env = map[string]string{"ANTHROPIC_API_KEY": "fictional"}
				changed := a
				changed.Claude = &other
				if u.Current(changed) {
					t.Fatal("a second lane with different login settings used this grant")
				}
				revoke()
				if u.Current(a) {
					t.Fatal("revoked grant still current")
				}
			} else if scenario == "partial" || scenario == "revoked" {
				if calls != 1 || len(u.Windows) != 0 {
					t.Fatal("used unreliable reading")
				}
			} else if calls != 0 || !u.Disabled {
				t.Fatal("read without a matching grant")
			}
		})
	}
}
