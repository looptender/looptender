package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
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

func withAccountSettings(t *testing.T, f *doctorFixture, settings string) {
	t.Helper()
	dir := t.TempDir()
	if settings != "" {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.loop["claude"].(map[string]any)["env"] = map[string]any{"CLAUDE_CONFIG_DIR": dir}
	f.save(t)
}

func headlessFixture(t *testing.T, agent string, block map[string]any) *doctorFixture {
	t.Helper()
	f := newDoctorFixture(t)
	delete(f.loop, "bb")
	f.loop["adapter"] = agent
	f.loop["provider"] = map[string]string{"claude": "claude-code", "codex": "codex"}[agent]
	settings := map[string]any{"cli": f.executable, "workdir": t.TempDir()}
	for k, v := range block {
		settings[k] = v
	}
	f.loop[agent] = settings
	f.save(t)
	return f
}

func TestDoctorSaysWhetherAHeadlessRouteMayEdit(t *testing.T) {
	type block = map[string]any
	for _, c := range []struct {
		name, agent    string
		block          block
		settings       string
		readsSettings  bool
		want, contains string
	}{
		{"claude, nothing set", "claude", nil, "", false, "warning", "names no account folder"},
		{"claude, empty account folder", "claude", nil, "", true, "warning", "settings.json was read too"},
		{"claude, unreadable account settings", "claude", nil, "{", true, "warning", "could not be read"},
		{"claude, account mode allows", "claude", nil, `{"permissions":{"defaultMode":"acceptEdits"}}`, true, "ok", "default permission mode"},
		{"claude, account mode plans only", "claude", nil, `{"permissions":{"defaultMode":"plan","allow":["Edit"]}}`, true, "warning", "sets no permission"},
		{"claude, account rule allows", "claude", nil, `{"permissions":{"allow":["Edit"]}}`, true, "ok", "allow rule for edits"},
		{"claude, account rule denies", "claude", block{"permission_mode": "acceptEdits"}, `{"permissions":{"deny":["Edit"]}}`, true, "warning", "refuses edits"},
		{"claude, acceptEdits", "claude", block{"permission_mode": "acceptEdits"}, "", false, "ok", "acceptEdits"},
		{"claude, plan", "claude", block{"permission_mode": "plan"}, `{"permissions":{"defaultMode":"acceptEdits"}}`, true, "warning", "permission mode plan"},
		{"claude, only a completion rule", "claude", block{"extra_args": []string{"--allowedTools", "Bash(/opt/example/bin/looptender complete:*)"}}, "", false, "warning", "sets no permission"},
		{"claude, settings argument", "claude", block{"extra_args": []string{"--settings", "/opt/example/settings.json"}}, "", false, "unavailable", "--settings"},
		{"codex, nothing set", "codex", nil, "", false, "warning", "config.toml may allow it and was not read"},
		{"codex, workspace-write", "codex", block{"sandbox": "workspace-write"}, "", false, "ok", "workspace-write"},
		{"codex, read-only", "codex", block{"sandbox": "read-only"}, "", false, "warning", "cannot change files"},
		{"codex, extra_args", "codex", block{"extra_args": []string{"-c", "example=1"}}, "", false, "unavailable", "extra_args"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := headlessFixture(t, c.agent, c.block)
			if c.readsSettings {
				withAccountSettings(t, f, c.settings)
			}
			code, r, _ := f.run(t, nil, "--offline")
			got := doctorCheckByID(t, r, "agent.primary.permission")
			if code != exitOK || got.Status != c.want || !strings.Contains(got.Message, c.contains) {
				t.Fatalf("exit %d, got %+v, want %s with %q", code, got, c.want, c.contains)
			}
			if (got.Status == "warning") != (got.Fix != "") {
				t.Fatalf("a next step belongs to a warning only: %+v", got)
			}
			if verdict := doctorVerdict(r); (got.Status == "warning") != strings.Contains(verdict, got.ID) {
				t.Fatalf("the verdict does not follow the check: %s", verdict)
			}
		})
	}
}

func TestDoctorSaysWhetherCodexMayRequestCompletion(t *testing.T) {
	for _, c := range []struct {
		name, sandbox, folder, want, message, fix string
	}{
		{"unnamed", "", "", "warning", "Codex's own default applies", "workspace-write"},
		{"read-only", "read-only", "", "warning", "cannot mark the loop complete", "workspace-write"},
		{"workspace-write", "workspace-write", "", "ok", "leaves a completion request", ""},
		{"workspace-write, folder withheld", "workspace-write", "withheld", "warning", "not given the request folder", "request_folder check"},
		{"workspace-write, writable state folder", "workspace-write", "writable", "unavailable", "not checked", ""},
		{"danger-full-access", "danger-full-access", "", "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := headlessFixture(t, "codex", map[string]any{"sandbox": c.sandbox})
			switch c.folder {
			case "writable":
				f.loop["codex"].(map[string]any)["writable_roots"] = []string{f.state}
				f.save(t)
			case "withheld":
				if err := os.MkdirAll(nativelane.Dir(f.state), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(nativelane.RequestsDir(f.state), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, r, _ := f.run(t, nil, "--offline")
			var got doctorCheck
			for _, check := range r.Checks {
				if check.ID == "agent.primary.completion" {
					got = check
				}
			}
			if got.Status != c.want || !strings.Contains(got.Message, c.message) || !strings.Contains(got.Fix, c.fix) {
				t.Errorf("%+v", got)
			}
			if c.want == "warning" && !strings.Contains(got.Fix, "Do not make the state folder writable") {
				t.Errorf("the fix does not protect the state folder: %+v", got)
			}
		})
	}
}

func TestInitSaysWhatEachCodexSandboxAllows(t *testing.T) {
	for sandbox, want := range map[string]string{
		"":                   "Codex's own default applies",
		"read-only":          "cannot mark the loop complete",
		"workspace-write":    "leaves a completion request",
		"danger-full-access": "",
	} {
		got := headlessCompletionNotice(config.Agent{Adapter: "codex", Codex: &config.Codex{Sandbox: sandbox}}, "/opt/example/bin/looptender", "/opt/example/loop/looptender.yaml", "darwin")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("sandbox %q: %s", sandbox, got)
		}
	}
}

func TestInitNamesTheRuleThatLetsTheAgentFinish(t *testing.T) {
	const cfgPath = "/opt/example/loop/looptender.yaml"
	claude := config.Agent{Adapter: "claude", Claude: &config.Claude{PermissionMode: "acceptEdits"}}
	if runtime.GOOS != "windows" {
		for _, program := range []string{"/opt/example/bin/looptender", "/opt/example tools/looptender"} {
			want := `extra_args: ["--allowedTools", "Bash('` + program + `' complete -c '` + cfgPath + `' --note 'Task completed and verified')", "Bash('` + program + `' await-user -c '` + cfgPath + `' --note 'Human input required; see the conversation')"]`
			if got := headlessCompletionNotice(claude, program, cfgPath, "darwin"); !strings.Contains(got, want) {
				t.Errorf("no rule named: %s", got)
			}
		}
	}
	for _, paths := range [][2]string{{"/opt/example (1)/looptender", cfgPath}, {"/opt/example/looptender", "/opt/example (1)/looptender.yaml"}} {
		if got := headlessCompletionNotice(claude, paths[0], paths[1], "darwin"); strings.Contains(got, "extra_args") || !strings.Contains(got, "parenthesis") {
			t.Errorf("a rule that cannot work was named: %s", got)
		}
	}
	if got := headlessCompletionNotice(claude, `C:\example\looptender.exe`, `C:\example\looptender.yaml`, "windows"); strings.Contains(got, "extra_args") || !strings.Contains(got, "not verified") {
		t.Errorf("an unverified Windows rule was named: %s", got)
	}
	for _, agent := range []string{"claude", "codex"} {
		f := newSetupFixture(t)
		code, out, errOut := f.run(t, append(f.args(), "--agent", agent), "")
		if code != exitOK || !strings.Contains(out, "`looptender complete`") {
			t.Errorf("%s: %d %s\n%s", agent, code, errOut, out)
		}
		cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
		if err != nil {
			t.Fatal(err)
		}
		if a := cfg.Loop.Agent; headlessPermissionSet(a) != "" || (a.Claude != nil && len(a.Claude.ExtraArgs) > 0) {
			t.Errorf("setup wrote a permission: %+v", a)
		}
	}
}

func TestDoctorWarnsAboutAFirstLoopThatInitMade(t *testing.T) {
	s := newSetupFixture(t)
	if code, _, errOut := s.run(t, append(s.args(), "--agent", "claude"), ""); code != exitOK {
		t.Fatal(errOut)
	}
	f := &doctorFixture{root: s.root, config: filepath.Join(s.destination, config.FileName)}
	_, r, _ := f.run(t, nil, "--offline")
	if got := doctorCheckByID(t, r, "agent.primary.permission"); got.Status != "warning" {
		t.Errorf("got %+v", got)
	}
	want := "warning"
	if runtime.GOOS == "windows" {
		want = "unavailable"
	}
	if got := doctorCheckByID(t, r, "agent.primary.allow_list"); got.Status != want {
		t.Errorf("got %+v", got)
	}
}

func TestDoctorNamesWhereAStandardRouteTakesItsPermission(t *testing.T) {
	for agent, want := range map[*config.Agent]string{
		{Adapter: "claude", Claude: &config.Claude{}}: "settings.json",
		{Adapter: "codex", Codex: &config.Codex{}}:    "config.toml",
	} {
		r := doctorReport{}
		doctorHeadlessPermission(&r, "example", *agent, true)
		if len(r.Checks) != 1 || !strings.Contains(r.Checks[0].Fix, want) || strings.Contains(r.Checks[0].Fix, "block") {
			t.Errorf("%s: %+v", agent.Adapter, r.Checks)
		}
	}
}
