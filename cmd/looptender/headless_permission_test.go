package main

import (
	"os"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestInitSaysAHeadlessAgentMayNotBeAbleToEdit(t *testing.T) {
	for agent, want := range map[string]string{"claude": "permission_mode: acceptEdits", "codex": "sandbox: workspace-write"} {
		f := newSetupFixture(t)
		code, out, errOut := f.run(t, append(f.args(), "--agent", agent, "--dry-run"), "")
		if code != exitOK || !strings.Contains(out, "Permissions: ") || !strings.Contains(out, want) {
			t.Errorf("%s: %d %s\n%s", agent, code, errOut, out)
		}
	}
	for _, a := range []config.Agent{
		{Adapter: "claude", Claude: &config.Claude{PermissionMode: "acceptEdits"}},
		{Adapter: "claude", Claude: &config.Claude{ExtraArgs: []string{"--allowedTools", "Edit"}}},
		{Adapter: "codex", Codex: &config.Codex{Sandbox: "workspace-write"}},
		{Adapter: "bb", BB: &config.BB{}},
	} {
		if got := headlessPermissionNotice(a); got != "" {
			t.Errorf("notice for %s that needs none: %s", a.Adapter, got)
		}
	}
}

func TestFallbacksAddWarnsWhenTheFirstRoutesPermissionIsNotCarried(t *testing.T) {
	for _, set := range []bool{true, false} {
		f := newAddFixture(t)
		if set {
			raw, err := os.ReadFile(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			edited := strings.Replace(string(raw), "    codex:\n", "    codex:\n        sandbox: workspace-write\n", 1)
			if edited == string(raw) {
				t.Fatalf("no codex block in the fixture:\n%s", raw)
			}
			if err := os.WriteFile(f.cfg, []byte(edited), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		code, out, errOut := f.add(t, "", "--non-interactive", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "pool-b", "--json")
		if code != exitOK {
			t.Fatalf("%d: %s", code, errOut)
		}
		if got := strings.Contains(out, "nothing was copied") && strings.Contains(out, "permission_mode: acceptEdits"); got != set {
			t.Errorf("first route sets a sandbox %t, warned %t:\n%s", set, got, out)
		}
		cfg, err := config.Load(f.cfg)
		if err != nil {
			t.Fatal(err)
		}
		if mode := cfg.FallbackSet.Candidates[0].Claude.PermissionMode; mode != "" {
			t.Errorf("a permission was written without being asked for: %q", mode)
		}
	}
}
