package nativelane

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

func providerFixture(t *testing.T, reverse bool) (File, Lane, *config.Config, time.Time) {
	t.Helper()
	return providerFixtureMode(t, reverse, "acceptEdits")
}

func providerFixtureMode(t *testing.T, reverse bool, mode string) (File, Lane, *config.Config, time.Time) {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	for _, provider := range []string{"claude-code", "codex"} {
		for _, k := range accounts.LoginSelectors(provider, accounts.EnvironmentNames(os.Environ())) {
			t.Setenv(k, "")
		}
	}
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Adapter: "claude", Provider: "claude-code", Group: "one", Claude: &config.Claude{Model: "claude-example", PermissionMode: mode, Effort: "low", Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(dir, "first")}}}
	b := config.Agent{Adapter: "codex", Provider: "codex", Group: "two", Codex: &config.Codex{Model: "codex-example", Sandbox: config.CodexWorkspaceWrite, RouteEffort: "high", Env: map[string]string{"CODEX_HOME": filepath.Join(dir, "second")}}}
	session := "00000000-0000-4000-8000-000000000001"
	output := strings.Split(weeklyClaudeTurn(t), "\n")[2]
	if reverse {
		a, b = b, a
		b.Claude.PermissionMode = "bypassPermissions"
		output = `{"type":"thread.started","thread_id":"` + session + `"}
{"type":"turn.failed","error":{"code":"usage_limit_reached","status":429}}`
	}
	if !reverse {
		b.Codex.Sandbox = "danger-full-access"
	}
	if err := Enable(dir, 1, 2, a.Provider); err != nil {
		t.Fatal(err)
	}
	r := spawnRequest(t, dir, "docs")
	r.Agent = a
	r.MoveRoutes = &config.Fallbacks{Candidates: []config.Candidate{{ID: "next", Lanes: config.LanesNewProvider, Agent: b}}}
	fake := &fakeSpawn{}
	deps := fake.deps(now.Add(-time.Hour))
	deps.Git = func(_ context.Context, _ string, args ...string) error {
		work := args[len(args)-2]
		if err := os.Mkdir(work, 0700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(work, ".git"), []byte("gitdir: "+filepath.Join(dir, "git-example")), 0600)
	}
	l, err := Spawn(t.Context(), r, deps)
	if err != nil || len(fake.started) != 1 {
		t.Fatal("spawn", err)
	}
	turn := TurnDir(dir, l.ID)
	if err := os.MkdirAll(turn, 0700); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"session": session, "run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "exit": "1", "stdout": output} {
		if err := os.WriteFile(filepath.Join(turn, key), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f, _, err := Load(dir)
	if err != nil || mode != "auto" && (l.ProviderRule == nil || f.Version != VersionWithProviderRule) {
		t.Fatal("provider rule version", err)
	}
	l.SessionID, l.State, l.ErrorClass, l.SettledAt = session, Errored, string(decide.ErrRateLimit), &now
	l.Limit = &Limit{Turn: now.Add(-59 * time.Minute), Model: a.Model(), AllModels: true, Final: l.MoveSettings == ""}
	f.Lanes[0] = l
	if err := save(dir, f); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Loop: config.Loop{Name: r.Loop, StateDir: dir, Agent: a}, FallbackSet: r.MoveRoutes}
	return f, l, cfg, now
}

func TestProviderLanePlanBindsFailurePermissionAndTask(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		f, l, cfg, now := providerFixture(t, reverse)
		dir := cfg.Loop.StateDir
		if task, ok := l.originalTask(dir); !ok || task != "Fictional brief: update the example docs page.\n" {
			t.Fatal("the original task was not preserved")
		}
		path := filepath.Join(dir, RecordFile)
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := f.PlanProviderMove(l, cfg, "next", config.LaneBounds{}, now, 0, nil)
		if !ok || p.Agent.Adapter == l.Adapter || p.Pending.FromSession != l.SessionID || p.Agent.Effort() != cfg.FallbackSet.Candidates[0].Effort() || providerPermission(p.Agent, HandoffPath(dir, l.ID)) != "accept-edits" {
			t.Fatal("wrong provider decision", ok, p.Pending)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte("Fictional brief")) {
			t.Fatal("planning wrote the record or copied the task")
		}
		l.PendingMove = &p.Pending
		f.Lanes[0] = l
		if err := save(dir, f); err != nil {
			t.Fatal(err)
		}
		got, _, err := Load(dir)
		if err != nil || *got.Lanes[0].PendingMove != p.Pending {
			t.Fatal("lost pending step", err)
		}
		if _, ok := got.PlanProviderMove(got.Lanes[0], cfg, "next", config.LaneBounds{}, now, 0, nil); !ok {
			t.Fatal("pending step no longer qualifies")
		}
		l.PendingMove.FromSession = "00000000-0000-4000-8000-000000000002"
		data, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(dir); err != ErrRecord {
			t.Fatal("inconsistent session accepted")
		}
	}
}

func TestProviderLaneRuleHoldsOnChange(t *testing.T) {
	for _, what := range []string{"off", "same", "disabled", "account", "task", "network", "session", "permission", "profile", "endpoint", "metered", "ceiling", "unreadable", "cap", "daily", "paused", "old", "final"} {
		t.Run(what, func(t *testing.T) {
			f, l, cfg, now := providerFixture(t, false)
			dir := cfg.Loop.StateDir
			c := &cfg.FallbackSet.Candidates[0]
			bounds := config.LaneBounds{}
			moved := 0
			write := func(path, body string) {
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch what {
			case "off":
				c.Lanes = ""
			case "same":
				c.Lanes = config.LanesSame
			case "disabled":
				c.Disabled = true
			case "account":
				c.Account = strings.Repeat("a", 32)
			case "task":
				write(filepath.Join(LaneDir(dir, l.ID), PromptName), "another task")
			case "network":
				write(filepath.Join(TurnDir(dir, l.ID), "stdout"), `{"type":"result","is_error":true,"api_error":"connection_error","session_id":"`+l.SessionID+`"}`)
			case "session":
				write(filepath.Join(TurnDir(dir, l.ID), "session"), "00000000-0000-4000-8000-000000000002")
			case "permission":
				cfg.Loop.Claude.PermissionMode = "plan"
			case "profile":
				c.Codex.ExtraArgs = []string{"--profile", "example"}
			case "endpoint":
				c.Codex.Env["OPENAI_BASE_URL"] = "https://example.com"
			case "metered":
				c.Billing = "metered"
			case "ceiling":
				bounds.Ceiling = "medium"
			case "unreadable":
				bounds.CeilingUnreadable = true
			case "cap":
				moved = 5
			case "daily":
				f.MaxPerDay = 1
			case "paused":
				if err := control.Save(dir, control.File{Enabled: true, Paused: true}); err != nil {
					t.Fatal(err)
				}
			case "old":
				l.ProviderRule = nil
			case "final":
				l.Limit.Final = true
			}
			f.Lanes[0] = l
			if _, ok := f.PlanProviderMove(l, cfg, c.ID, bounds, now, moved, nil); ok {
				t.Fatal("planned after change")
			}
		})
	}
}

func TestProviderLaneClaudeAutoHoldsOnCodexFull(t *testing.T) {
	f, l, cfg, now := providerFixtureMode(t, false, "auto")
	if l.ProviderRule != nil || cfg.FallbackSet.Candidates[0].Codex.Sandbox != "danger-full-access" {
		t.Fatal("Claude auto must not grant a Codex full step")
	}
	if _, ok := f.PlanProviderMove(l, cfg, "next", config.LaneBounds{}, now, 0, nil); ok {
		t.Fatal("Codex has no auto permission")
	}
}
