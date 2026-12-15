package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func codexRoute(sandbox string, extra ...string) config.Agent {
	return config.Agent{Adapter: "codex", Provider: "codex", Codex: &config.Codex{CLI: "/example/bin/codex", Sandbox: sandbox, Model: "example-model", ExtraArgs: extra, Env: map[string]string{"CODEX_HOME": "/example/codex-home"}}}
}

func TestCheckRouteKeepsTheProfileShownAtEnable(t *testing.T) {
	claude := config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{}}
	for _, c := range []struct {
		name     string
		route    config.Agent
		provider string
		refused  string
	}{
		{"claude lane on a claude loop", claude, "claude-code", ""},
		{"claude route without a provider name", config.Agent{Adapter: "claude", Claude: &config.Claude{}}, "claude-code", ""},
		{"codex workspace-write", codexRoute("workspace-write", "-c", "model_reasoning_effort=medium"), "codex", ""},
		{"codex route on a claude loop", codexRoute("workspace-write"), "claude-code", "lane provider"},
		{"claude route on a codex loop", claude, "codex", "lane provider"},
		{"codex sandbox unset", codexRoute(""), "codex", "read-only default"},
		{"codex read-only", codexRoute("read-only"), "codex", "sandbox: workspace-write"},
		{"codex full access", codexRoute("danger-full-access"), "codex", "sandbox: workspace-write"},
		{"bypass flag", codexRoute("workspace-write", "--dangerously-bypass-approvals-and-sandbox"), "codex", "cannot carry"},
		{"yolo", codexRoute("workspace-write", "--yolo"), "codex", "cannot carry"},
		{"full auto", codexRoute("workspace-write", "--full-auto"), "codex", "cannot carry"},
		{"approve for me", codexRoute("workspace-write", "--approve-for-me"), "codex", "cannot carry"},
		{"trust", codexRoute("workspace-write", "--trust"), "codex", "cannot carry"},
		{"approval policy flag", codexRoute("workspace-write", "-a", "never"), "codex", "cannot carry"},
		{"approval policy joined", codexRoute("workspace-write", "-anever"), "codex", "cannot carry"},
		{"sandbox flag", codexRoute("workspace-write", "-s", "danger-full-access"), "codex", "cannot carry"},
		{"sandbox flag joined", codexRoute("workspace-write", "-sdanger-full-access"), "codex", "cannot carry"},
		{"sandbox long form", codexRoute("workspace-write", "--sandbox=danger-full-access"), "codex", "cannot carry"},
		{"add dir", codexRoute("workspace-write", "--add-dir", "/example/elsewhere"), "codex", "cannot carry"},
		{"add dir joined", codexRoute("workspace-write", "--add-dir=/example/elsewhere"), "codex", "cannot carry"},
		{"working root", codexRoute("workspace-write", "-C", "/example/elsewhere"), "codex", "cannot carry"},
		{"working root long", codexRoute("workspace-write", "--cd=/example/elsewhere"), "codex", "cannot carry"},
		{"sandbox mode override", codexRoute("workspace-write", "-c", `sandbox_mode="danger-full-access"`), "codex", "sandbox_mode"},
		{"writable roots override", codexRoute("workspace-write", "--config", `sandbox_workspace_write.writable_roots=["/example"]`), "codex", "writable_roots"},
		{"approval policy override", codexRoute("workspace-write", "-c", `approval_policy="never"`), "codex", "approval_policy"},
		{"hook trust bypass", codexRoute("workspace-write", "--dangerously-bypass-hook-trust"), "codex", "cannot carry"},
		{"profile", codexRoute("workspace-write", "-p", "example"), "codex", "cannot carry"},
		{"profile joined", codexRoute("workspace-write", "-pexample"), "codex", "cannot carry"},
		{"profile long", codexRoute("workspace-write", "--profile=example"), "codex", "cannot carry"},
		{"remote", codexRoute("workspace-write", "--remote", "ws://127.0.0.1:1"), "codex", "cannot carry"},
		{"remote joined", codexRoute("workspace-write", "--remote=ws://127.0.0.1:1"), "codex", "cannot carry"},
		{"ignore rules", codexRoute("workspace-write", "--ignore-rules"), "codex", "cannot carry"},
		{"ignore user config", codexRoute("workspace-write", "--ignore-user-config"), "codex", "cannot carry"},
		{"managed worktree", codexRoute("workspace-write", "--worktree"), "codex", "cannot carry"},
		{"feature switch", codexRoute("workspace-write", "--enable", "example"), "codex", "cannot carry"},
		{"sandbox permissions", codexRoute("workspace-write", "-c", `sandbox_permissions=["disk-full-read-access"]`), "codex", "sandbox_permissions"},
		{"sandbox permissions joined", codexRoute("workspace-write", `-csandbox_permissions=["disk-full-read-access"]`), "codex", "sandbox_permissions"},
		{"sandbox permissions long", codexRoute("workspace-write", `--config=sandbox_permissions=["disk-full-read-access"]`), "codex", "sandbox_permissions"},
		{"network access", codexRoute("workspace-write", "-c", "sandbox_workspace_write.network_access=true"), "codex", "sandbox_workspace_write"},
		{"quoted key", codexRoute("workspace-write", "-c", `"sandbox_mode"="danger-full-access"`), "codex", "sandbox_mode"},
		{"profile key", codexRoute("workspace-write", "-c", "profile=example"), "codex", "profile"},
		{"permission profile", codexRoute("workspace-write", "-c", "default_permissions=example"), "codex", "default_permissions"},
		{"hooks", codexRoute("workspace-write", "-c", "hooks.Stop=[]"), "codex", "hooks"},
		{"notify", codexRoute("workspace-write", "-c", `notify=["/example/bin/tool"]`), "codex", "notify"},
		{"approvals reviewer", codexRoute("workspace-write", "-c", "apps._default.approvals_reviewer=auto"), "codex", "apps"},
		{"project trust", codexRoute("workspace-write", "-c", `projects."/example/repo".trust_level="trusted"`), "codex", "projects"},
		{"mcp server", codexRoute("workspace-write", "-c", `mcp_servers.example.command="/example/bin/tool"`), "codex", "mcp_servers"},
		{"last message file", codexRoute("workspace-write", "-o", "/example/out.txt"), "codex", "cannot carry"},
		{"last message file joined", codexRoute("workspace-write", "-o/example/out.txt"), "codex", "cannot carry"},
		{"last message file long", codexRoute("workspace-write", "--output-last-message=/example/out.txt"), "codex", "cannot carry"},
		{"cyber access program", codexRoute("workspace-write", "--cyber-access-program", "standard"), "codex", "cannot carry"},
		{"dangling config", codexRoute("workspace-write", "-c"), "codex", "cannot set"},
		{"claude route with a custom provider label", config.Agent{Adapter: "claude", Provider: "example-provider", Claude: &config.Claude{}}, "claude-code", ""},
		{"grok build", config.Agent{Adapter: "cursor", Provider: "cursor", Cursor: &config.Cursor{Transport: "acp"}}, "cursor", "not supported yet"},
		{"antigravity", config.Agent{Adapter: "antigravity", Provider: "antigravity", Antigravity: &config.Antigravity{}}, "antigravity", "not supported yet"},
		{"bb", config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{}}, "claude-code", "not supported yet"},
	} {
		err := CheckRoute(c.route, c.provider)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("%s: got %v, want a refusal naming %q", c.name, err, c.refused)
		}
		if c.refused != "" && c.refused != "lane provider" {
			if _, err := LaneAgent(c.route, "/w", "/s/out/handoff.json", "a"); err == nil {
				t.Errorf("%s: LaneAgent accepted a refused route", c.name)
			}
		}
	}
}

func TestCodexLaneAgentAddsOnlyTheHandoffFolder(t *testing.T) {
	route := codexRoute("workspace-write", "-c", "model_reasoning_effort=medium")
	a, err := LaneAgent(route, "/example/state/native-lanes/docs/worktree", "/example/state/native-lanes/docs/out/handoff.json", "docs")
	if err != nil {
		t.Fatal(err)
	}
	c := a.Codex
	if c.Workdir != "/example/state/native-lanes/docs/worktree" || c.Sandbox != "workspace-write" || c.Env[EnvHandoff] != "/example/state/native-lanes/docs/out/handoff.json" || c.Env[EnvLaneID] != "docs" || c.Env["CODEX_HOME"] != "/example/codex-home" {
		t.Fatalf("lane agent %+v", c)
	}
	if len(c.AddDirs) != 1 || c.AddDirs[0] != "/example/state/native-lanes/docs/out" {
		t.Fatalf("added folders %v", c.AddDirs)
	}
	if route.Codex.AddDirs != nil || route.Codex.Env[EnvLaneID] != "" {
		t.Fatal("the configured route was changed")
	}
}

func TestCodexLaneAgentDropsTheCoordinatorsWritableRootsAndNetwork(t *testing.T) {
	route := codexRoute("workspace-write")
	route.Codex.WritableRoots, route.Codex.NetworkAccess = []string{"/example/notes"}, true
	a, err := LaneAgent(route, "/example/state/native-lanes/docs/worktree", "/example/state/native-lanes/docs/out/handoff.json", "docs")
	if err != nil {
		t.Fatal(err)
	}
	if a.Codex.WritableRoots != nil || a.Codex.NetworkAccess {
		t.Fatalf("lane agent %+v", a.Codex)
	}
	if len(route.Codex.WritableRoots) != 1 || !route.Codex.NetworkAccess {
		t.Fatal("the configured route was changed")
	}
}

func TestClaudeLaneAgentDropsTheCoordinatorsAddDirsAndKeepsTheHandoffRules(t *testing.T) {
	rules := "Bash(git:*),Edit(//example/state/native-lanes/*/out/handoff.json),Edit(//example/state/native-lanes/*/out/report.md)"
	extra := []string{"--allowedTools", rules, "--add-dir", "/example/notes", "--add-dir=/example/loop/briefs", "--add-dir", "/example/loop/briefs"}
	route := config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{CLI: "/example/bin/claude", PermissionMode: "acceptEdits", ExtraArgs: extra}}
	kept, err := LaneAgent(route, "/example/state/native-lanes/docs/worktree", "/example/state/native-lanes/docs/out/handoff.json", "docs")
	if err != nil {
		t.Fatal(err)
	}
	keptWant := []string{"--allowedTools", "Bash(git:*)", "--add-dir", "/example/notes", "--add-dir=/example/loop/briefs", "--add-dir", "/example/loop/briefs", "--allowedTools", "Edit(//example/state/native-lanes/docs/out/handoff.json),Edit(//example/state/native-lanes/docs/out/report.md)"}
	if !slices.Equal(kept.Claude.ExtraArgs, keptWant) {
		t.Fatalf("a loop without the opt-in lost its folders: %v", kept.Claude.ExtraArgs)
	}
	a, err := LaneAgentWith(route, "/example/state/native-lanes/docs/worktree", "/example/state/native-lanes/docs/out/handoff.json", "docs", true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--allowedTools", "Bash(git:*)", "--allowedTools", "Edit(//example/state/native-lanes/docs/out/handoff.json),Edit(//example/state/native-lanes/docs/out/report.md)"}
	if got := a.Claude.ExtraArgs; !slices.Equal(got, want) {
		t.Fatalf("lane extra args %v", got)
	}
	if len(route.Claude.ExtraArgs) != len(extra) {
		t.Fatal("the configured route was changed")
	}
}

func TestClaudeLaneHandoffRulesNameOnlyTheLanesOwnFolder(t *testing.T) {
	wild := "Edit(//example/state/native-lanes/*/out/handoff.json),Edit(//example/state/native-lanes/*/out/report.md)"
	own := func(id string) []string {
		return []string{"Edit(//example/state/native-lanes/" + id + "/out/handoff.json)", "Edit(//example/state/native-lanes/" + id + "/out/report.md)"}
	}
	for _, c := range []struct {
		name  string
		extra []string
		keep  []string
		scope bool
	}{
		{"one comma list", []string{"--allowedTools", "Bash(git:*)," + wild}, []string{"Bash(git:*)"}, true},
		{"joined form", []string{"--allowedTools=Bash(gh:*)," + wild, "--model", "example-model"}, []string{"Bash(gh:*)"}, true},
		{"dashed name, values apart", []string{"--allowed-tools", "Bash(go:*)", "Edit(//example/state/native-lanes/*/out/handoff.json)", "Edit(//other/state/native-lanes/other/out/report.md)", "--add-dir", "/example/notes"}, []string{"Bash(go:*)"}, true},
		{"the old handoff path and another lane's", []string{"--allowedTools", "Edit(//example/state/native-lanes/*/handoff.json) Edit(//example/state/native-lanes/b/out/handoff.json)"}, nil, true},
		{"no lane rules on the route", []string{"--allowedTools", "Bash(git:*)"}, []string{"Bash(git:*)"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			route := config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{CLI: "/example/bin/claude", ExtraArgs: c.extra}}
			for _, id := range []string{"a", "b"} {
				lane, err := LaneAgentWith(route, "/example/state/native-lanes/"+id+"/worktree", "/example/state/native-lanes/"+id+"/out/handoff.json", id, true)
				if err != nil {
					t.Fatal(err)
				}
				var rules, laneRules []string
				for i, arg := range lane.Claude.ExtraArgs {
					if arg == "--add-dir" {
						t.Fatalf("an added folder: %v", lane.Claude.ExtraArgs)
					}
					if arg == "--allowedTools" && i+1 < len(lane.Claude.ExtraArgs) {
						rules = append(rules, splitClaudeRules(lane.Claude.ExtraArgs[i+1])...)
					}
				}
				for _, r := range rules {
					if strings.Contains(r, "/native-lanes/") {
						laneRules = append(laneRules, r)
					}
				}
				var want []string
				if c.scope {
					want = own(id)
				}
				if !slices.Equal(laneRules, want) {
					t.Fatalf("lane %s rules %v, want %v", id, laneRules, want)
				}
				for _, r := range laneRules {
					if strings.Contains(r, "*") {
						t.Fatalf("lane %s keeps a wildcard: %s", id, r)
					}
				}
				for _, k := range c.keep {
					if !slices.Contains(rules, k) {
						t.Fatalf("lane %s lost %s: %v", id, k, rules)
					}
				}
			}
		})
	}
	route := config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{ExtraArgs: []string{"--allowedTools", wild}}}
	if _, err := LaneAgent(route, "/example/st*te/native-lanes/a/worktree", "/example/st*te/native-lanes/a/out/handoff.json", "a"); err == nil {
		t.Fatal("a handoff folder with a glob character was named in a rule")
	}
}

func TestClaudeLaneWithoutTheOptInKeepsAddDirsExactly(t *testing.T) {
	extra := []string{"--model-hint", "x", "--add-dir", "/example/notes", "--add-dir=/example/b", "--permission-mode", "acceptEdits"}
	route := config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{ExtraArgs: extra}}
	lane, err := LaneAgent(route, "/example/state/native-lanes/a/worktree", "/example/state/native-lanes/a/out/handoff.json", "a")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lane.Claude.ExtraArgs, extra) {
		t.Fatalf("lane args %v, want %v", lane.Claude.ExtraArgs, extra)
	}
}

func TestClaudeRulePathProblem(t *testing.T) {
	for _, c := range []struct {
		path, goos string
		ok         bool
	}{
		{"/example/state", "linux", true},
		{"/example/state-1_2.x", "darwin", true},
		{"C:\\example\\state", "windows", true},
		{"/example/with space", "linux", false},
		{"/example/a,b", "linux", false},
		{"/example/a(b)", "linux", false},
		{"/example/st*te", "linux", false},
		{"/example/st?te", "linux", false},
		{"/example/[state]", "linux", false},
		{"/example/{a,b}", "linux", false},
		{"/example/!state", "linux", false},
		{"/example/#state", "linux", false},
		{"/example/a:b", "linux", false},
		{"/example/a\\b", "linux", false},
		{"C:\\example\\st*te", "windows", false},
	} {
		if got := ClaudeRulePathProblem(c.path, c.goos) == ""; got != c.ok {
			t.Errorf("%q on %s: ok %t, want %t", c.path, c.goos, got, c.ok)
		}
	}
}

func TestLaneProviderRecordVersions(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		ok   bool
	}{
		"v1 without provider": {`{"version":1,"enabled":true,"maxActive":1,"maxPerDay":1,"lanes":[]}`, true},
		"v2 with provider":    {`{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[]}`, true},
		"v1 with provider":    {`{"version":1,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[]}`, false},
		"v2 without provider": {`{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"lanes":[]}`, false},
		"v3":                  {`{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[]}`, false},
	} {
		dir := t.TempDir()
		os.MkdirAll(Dir(dir), 0o700)
		os.WriteFile(filepath.Join(Dir(dir), fileName), []byte(c.body), 0o600)
		if _, _, err := Load(dir); (err == nil) != c.ok {
			t.Errorf("%s: err %v", name, err)
		}
	}
	dir := t.TempDir()
	if err := Enable(dir, 1, 1, "grok"); err == nil {
		t.Fatal("an unsupported lane provider was recorded")
	}
	if f, _, _ := Load(dir); f.Provider() != LegacyLaneProvider {
		t.Fatalf("a record with no provider runs %q lanes", f.Provider())
	}
	if err := Enable(dir, 1, 1, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(Dir(dir), fileName)); !strings.Contains(string(b), `"version": 1`) || strings.Contains(string(b), "laneProvider") {
		t.Fatalf("a Claude Code loop's record was written as %s", b)
	}
	if err := Enable(dir, 1, 1, "codex"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(Dir(dir), fileName))
	if f, _, err := Load(dir); err != nil || f.Provider() != "codex" || !strings.Contains(string(b), `"version": 2`) {
		t.Fatalf("enabled record %s %v", b, err)
	}
}

func TestSpawnChecksTheLaneProviderAndTheWindow(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	Enable(dir, 2, 10, "claude-code")
	f := &fakeSpawn{}
	r := spawnRequest(t, dir, "docs")
	r.Agent = codexRoute("workspace-write")
	if _, err := Spawn(context.Background(), r, f.deps(now)); err == nil || !strings.Contains(err.Error(), "lane provider") || len(f.gitCalls) != 0 {
		t.Fatalf("a codex lane on a claude-code loop: %v", err)
	}
	Enable(dir, 2, 10, "codex")
	r.SpentUntil = now.Add(time.Hour)
	if _, err := Spawn(context.Background(), r, f.deps(now)); !errors.Is(err, ErrWindowSpent) || len(f.gitCalls) != 0 {
		t.Fatalf("spawn into a spent window: %v", err)
	}
	r.SpentUntil = now.Add(-time.Minute)
	lane, err := Spawn(context.Background(), r, f.deps(now))
	if err != nil || lane.State != Running || lane.Adapter != "codex" {
		t.Fatalf("codex lane: %+v %v", lane, err)
	}
	if fi, err := os.Stat(OutDir(dir, "docs")); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("handoff folder: %v", err)
	}
	c := f.started[0].Codex
	if c.Env[EnvHandoff] != filepath.Join(OutDir(dir, "docs"), "handoff.json") || c.AddDirs[0] != OutDir(dir, "docs") {
		t.Fatalf("lane agent %+v", c)
	}
	r2 := spawnRequest(t, dir, "tests")
	if _, err := Spawn(context.Background(), r2, f.deps(now)); err == nil || !strings.Contains(err.Error(), "lane provider") {
		t.Fatalf("a claude lane on a codex loop: %v", err)
	}
}

func TestWindowSpent(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		name  string
		u     *state.UsageLimit
		spent bool
	}{
		{"no reading", nil, false},
		{"this route, future reset", &state.UsageLimit{Target: "primary", ResetsAt: now.Add(time.Hour)}, true},
		{"this route, past reset", &state.UsageLimit{Target: "primary", ResetsAt: now.Add(-time.Second)}, false},
		{"this route, reset now", &state.UsageLimit{Target: "primary", ResetsAt: now}, false},
		{"another route", &state.UsageLimit{Target: "codex-b", ResetsAt: now.Add(time.Hour)}, false},
	} {
		if _, spent := WindowSpent(c.u, "primary", now); spent != c.spent {
			t.Errorf("%s: spent %v", c.name, spent)
		}
	}
}

func TestSettleReadsTheHandoffFolderThenTheOldPath(t *testing.T) {
	handoff := `{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"%s","availability":"available","blocker":"none","evidenceRefs":["example-pr-1"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}`
	dir := t.TempDir()
	os.MkdirAll(OutDir(dir, "docs"), 0o700)
	if h := readHandoff(dir, "docs"); h.Valid {
		t.Fatal("no handoff read as valid")
	}
	os.WriteFile(LegacyHandoffPath(dir, "docs"), []byte(strings.Replace(handoff, "%s", "complete", 1)), 0o600)
	if h := readHandoff(dir, "docs"); !h.Valid || h.Outcome != "complete" || HandoffFor(dir, "docs") != LegacyHandoffPath(dir, "docs") {
		t.Fatalf("old path: %+v", h)
	}
	os.WriteFile(HandoffPath(dir, "docs"), []byte(strings.Replace(handoff, "%s", "complete", 1)), 0o600)
	if h := readHandoff(dir, "docs"); !h.Valid || h.Outcome != "complete" || HandoffFor(dir, "docs") != HandoffPath(dir, "docs") {
		t.Fatalf("handoff folder: %+v", h)
	}
	os.Remove(HandoffPath(dir, "docs"))
	if err := syscallMkfifo(HandoffPath(dir, "docs")); err == nil {
		done := make(chan Handoff, 1)
		go func() { done <- readHandoff(dir, "docs") }()
		select {
		case h := <-done:
			if h.Valid {
				t.Fatal("a FIFO read as a handoff")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("reading a FIFO handoff blocked")
		}
		os.Remove(HandoffPath(dir, "docs"))
	}
	os.WriteFile(HandoffPath(dir, "docs"), []byte("{}"), 0o600)
	if h := readHandoff(dir, "docs"); h.Valid {
		t.Fatal("an invalid handoff in the folder fell back to the old path")
	}
}
