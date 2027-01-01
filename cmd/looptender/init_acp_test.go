package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/acpregistry"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestInitACPExplicitCommandPreviewAndCreate(t *testing.T) {
	f := newSetupFixture(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var discovered []string
	lookup := func(name string) (string, error) {
		discovered = append(discovered, name)
		if name == "example-acp-agent" {
			return self, nil
		}
		return "", exec.ErrNotFound
	}
	args := append(f.args(), "--agent", "acp", "--acp-command", "example-acp-agent", "--acp-arg", "--acp", "--acp-arg", "--stdio", "--json")
	invoke := func(a []string) initReport {
		t.Helper()
		var out, errOut bytes.Buffer
		code := setupLoop(env{context.Background(), &out, &errOut}, a, strings.NewReader(""), lookup)
		if code != 0 {
			t.Fatalf("setup %d: %s %s", code, &out, &errOut)
		}
		return decodeInitReport(t, out.String())
	}

	preview := invoke(append(args, "--dry-run"))
	if _, err := os.Stat(filepath.Dir(f.destination)); !os.IsNotExist(err) {
		t.Fatal("preview wrote files")
	}
	if preview.Outcome != "preview" || preview.Primary.Agent.Adapter != "acp" || preview.Primary.Agent.Provider != "acp" || preview.Primary.Agent.Group != "acp" || preview.Primary.Agent.Workdir != f.project {
		t.Fatalf("unexpected preview report: %+v", preview)
	}
	if !strings.Contains(strings.Join(preview.Limitations, " "), initACPNotice) {
		t.Fatal("missing ACP notice in preview limitations")
	}

	created := invoke(args)
	preview.Outcome = "created"
	if !reflect.DeepEqual(preview, created) {
		t.Fatalf("preview and created differ:\npreview: %+v\ncreated: %+v", preview, created)
	}

	cfg, err := config.Load(created.ConfigPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.Loop.Adapter != "acp" || cfg.Loop.ACP == nil {
		t.Fatalf("unexpected loaded config: %+v", cfg.Loop)
	}
	wantCmd := []string{self, "--acp", "--stdio"}
	if !reflect.DeepEqual(cfg.Loop.ACP.Command, wantCmd) {
		t.Fatalf("acp.command = %v, want %v", cfg.Loop.ACP.Command, wantCmd)
	}
	if cfg.Loop.ACP.Workdir != f.project || cfg.FallbackSet != nil {
		t.Fatalf("unexpected ACP setup: %+v", cfg.Loop)
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil || ctl.Enabled {
		t.Fatalf("setup enabled supervision: %v %+v", err, ctl)
	}
	if !reflect.DeepEqual(discovered, []string{"example-acp-agent", "example-acp-agent"}) {
		t.Fatalf("discovered = %v", discovered)
	}

	fText := newSetupFixture(t)
	var outText, errText bytes.Buffer
	textArgs := append(fText.args(), "--agent", "acp", "--acp-command", "example-acp-agent", "--acp-arg", "--stdio", "--dry-run")
	code := setupLoop(env{context.Background(), &outText, &errText}, textArgs, strings.NewReader(""), lookup)
	if code != 0 || !strings.Contains(outText.String(), initACPNotice) {
		t.Fatalf("text dry-run %d: out=%q err=%q", code, outText.String(), errText.String())
	}
}

func TestInitACPLocalRegistryInstalledAndRefusals(t *testing.T) {
	target, err := acpregistry.PlatformTarget(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported test platform: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	writeRegistry := func(t *testing.T, dir string) string {
		t.Helper()
		reg := acpregistry.Catalog{
			Version: "1.0.0",
			Agents: []acpregistry.Entry{
				{
					ID:      "example-installed",
					Name:    "Example Installed ACP",
					Version: "1.4.0",
					Distribution: acpregistry.Distribution{
						Binary: map[string]acpregistry.BinaryTarget{
							target: {
								Archive: "https://example.com/example-installed.tar.gz",
								Cmd:     "./example-installed-acp",
								Args:    []string{"--acp", "--stdio"},
								Env:     map[string]string{"EXAMPLE_PROFILE": "local"},
							},
						},
					},
				},
				{
					ID:      "example-uninstalled",
					Name:    "Example Uninstalled ACP",
					Version: "2.0.0",
					Distribution: acpregistry.Distribution{
						Binary: map[string]acpregistry.BinaryTarget{
							target: {
								Archive: "https://example.com/example-uninstalled.tar.gz",
								Cmd:     "./example-uninstalled-acp",
								Args:    []string{"--stdio"},
							},
						},
					},
				},
				{
					ID:      "example-npx-only",
					Name:    "Example NPX Only ACP",
					Version: "0.3.0",
					Distribution: acpregistry.Distribution{
						Npx: &acpregistry.PackageTarget{
							Package: "@example/acp-agent@0.3.0",
							Args:    []string{"--stdio"},
						},
					},
				},
			},
		}
		raw, err := json.Marshal(reg)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "registry.json")
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	lookup := func(name string) (string, error) {
		if name == "example-installed-acp" {
			return self, nil
		}
		return "", exec.ErrNotFound
	}

	t.Run("installed binary from registry.json", func(t *testing.T) {
		f := newSetupFixture(t)
		regPath := writeRegistry(t, f.root)
		args := append(f.args(), "--agent", "acp", "--acp-registry", regPath, "--acp-agent", "example-installed", "--json")
		var out, errOut bytes.Buffer
		code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), lookup)
		if code != 0 {
			t.Fatalf("setup %d: %s %s", code, &out, &errOut)
		}
		rep := decodeInitReport(t, out.String())
		cfg, err := config.Load(rep.ConfigPath)
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		wantCmd := []string{self, "--acp", "--stdio"}
		if cfg.Loop.ACP == nil || !reflect.DeepEqual(cfg.Loop.ACP.Command, wantCmd) || cfg.Loop.ACP.Env["EXAMPLE_PROFILE"] != "local" {
			t.Fatalf("unexpected ACP config: %+v", cfg.Loop.ACP)
		}
	})

	t.Run("single agent.json manifest", func(t *testing.T) {
		f := newSetupFixture(t)
		single := acpregistry.Entry{
			ID:      "example-single",
			Name:    "Example Single ACP",
			Version: "1.0.0",
			Distribution: acpregistry.Distribution{
				Binary: map[string]acpregistry.BinaryTarget{
					target: {Cmd: "example-installed-acp", Args: []string{"--stdio"}},
				},
			},
		}
		raw, err := json.Marshal(single)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(f.root, "agent.json")
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		args := append(f.args(), "--agent", "acp", "--acp-registry", p, "--acp-agent", "example-single", "--dry-run", "--json")
		var out, errOut bytes.Buffer
		code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), lookup)
		if code != 0 {
			t.Fatalf("setup %d: %s %s", code, &out, &errOut)
		}
	})

	for _, tc := range []struct {
		name    string
		agentID string
		want    []string
	}{
		{"uninstalled binary archive", "example-uninstalled", []string{"example-uninstalled", "never downloads or auto-installs", "--acp-command"}},
		{"npx only entry", "example-npx-only", []string{"example-npx-only", "npx", "never downloads or auto-installs", "--acp-command"}},
		{"missing agent ID", "example-missing", []string{"not found in ACP registry"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSetupFixture(t)
			regPath := writeRegistry(t, f.root)
			args := append(f.args(), "--agent", "acp", "--acp-registry", regPath, "--acp-agent", tc.agentID, "--json")
			var out, errOut bytes.Buffer
			code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), lookup)
			if code == 0 || out.Len() != 0 {
				t.Fatalf("expected refusal, got code %d stdout %q stderr %q", code, out.String(), errOut.String())
			}
			for _, w := range tc.want {
				if !strings.Contains(errOut.String(), w) {
					t.Fatalf("stderr %q missing %q", errOut.String(), w)
				}
			}
			if _, err := os.Stat(filepath.Dir(f.destination)); !os.IsNotExist(err) {
				t.Fatal("refused registry init wrote files")
			}
		})
	}
}

func TestInitACPRefusesIncompatibleOptionsWithoutWrites(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (string, error) {
		if name == "example-acp-agent" || name == "codex" {
			return self, nil
		}
		return "", exec.ErrNotFound
	}
	cases := []struct {
		name  string
		extra []string
		want  string
	}{
		{"missing command and registry", []string{"--agent", "acp"}, "--agent acp requires either --acp-command"},
		{"command and registry combined", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--acp-registry", "reg.json", "--acp-agent", "example"}, "not both"},
		{"arg without command", []string{"--agent", "acp", "--acp-arg", "--stdio"}, "--acp-arg requires --acp-command"},
		{"registry without agent", []string{"--agent", "acp", "--acp-registry", "reg.json"}, "must be given together"},
		{"agent without registry", []string{"--agent", "acp", "--acp-agent", "example"}, "must be given together"},
		{"acp flag on codex", []string{"--agent", "codex", "--acp-command", "example-acp-agent"}, "apply only to --agent acp"},
		{"fallback in the primary's quota group", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--group", "shared", "--fallback", "codex:shared"}, "fallbacks add with --model and a new --group"},
		{"acp as a fallback", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--fallback", "acp:other"}, "fallback must be claude or codex"},
		{"routes standard refused", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--routes", "standard"}, "--routes standard covers bb, claude and codex loops"},
		{"account dir refused", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--account-dir", "/tmp/example"}, "does not support --account-dir"},
		{"model with a space", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--model", "example model"}, "--model for --agent acp must be one value the agent offers"},
		{"effort refused", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--effort", "high"}, "--toolchain and --effort apply only with --role coordinator"},
		{"thread refused", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--thread", "thr_example"}, "only used with bb"},
		{"coordinator role refused", []string{"--agent", "acp", "--acp-command", "example-acp-agent", "--role", "coordinator"}, "--role coordinator needs a headless --agent claude or codex; acp is not supported"},
		{"missing executable", []string{"--agent", "acp", "--acp-command", "missing-acp-agent"}, "never downloads or auto-installs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSetupFixture(t)
			args := append(f.args(), append(tc.extra, "--json")...)
			var out, errOut bytes.Buffer
			code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), lookup)
			if code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.want) {
				t.Fatalf("code=%d out=%q err=%q, want substring %q", code, out.String(), errOut.String(), tc.want)
			}
			if _, err := os.Stat(filepath.Dir(f.destination)); !os.IsNotExist(err) {
				t.Fatal("refused init wrote files")
			}
		})
	}
}

func acpFallbackLookup(t *testing.T) func(string) (string, error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return func(name string) (string, error) {
		if name == "example-acp-agent" || name == "codex" {
			return self, nil
		}
		return "", exec.ErrNotFound
	}
}

func requireACPLoopWithOneCodexFallback(t *testing.T, path, group string) *config.Config {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.Adapter != "acp" || cfg.Loop.Probe.Kind != "acp" || cfg.Loop.SwitchBack.Enabled {
		t.Fatalf("loop = %+v", cfg.Loop)
	}
	if cfg.FallbackSet == nil || len(cfg.FallbackSet.Candidates) != 1 {
		t.Fatalf("fallbacks = %+v, want only the one named", cfg.FallbackSet)
	}
	if c := cfg.FallbackSet.Candidates[0]; c.Adapter != "codex" || c.Group != group || c.Probe.Kind != "codex" {
		t.Fatalf("fallback = %+v", c)
	}
	return cfg
}

func TestInitACPAddsOnlyTheNamedFallback(t *testing.T) {
	f := newSetupFixture(t)
	args := append(f.args(), "--agent", "acp", "--acp-command", "example-acp-agent", "--fallback", "codex:other")
	var out, errOut bytes.Buffer
	if code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), acpFallbackLookup(t)); code != 0 {
		t.Fatalf("setup %d: %s", code, &errOut)
	}
	cfg := requireACPLoopWithOneCodexFallback(t, filepath.Join(f.destination, config.FileName), "other")
	if !reflect.DeepEqual(cfg.Loop.Errors.FailoverOn, []string{"rate_limit"}) {
		t.Fatalf("failover_on = %v", cfg.Loop.Errors.FailoverOn)
	}
}

func TestInitACPGuidedFallbackAnswerIsAccepted(t *testing.T) {
	f := newSetupFixture(t)
	args := []string{"--name", "example-loop", "--project", f.project, "--directory", f.destination, "--task", "Fictional task", "--with-goal=false", "--agent", "acp", "--acp-command", "example-acp-agent"}
	answers := "\n\n\n\ncodex\n\nother\n" + strings.Repeat("\n", 20)
	var out, errOut bytes.Buffer
	if code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(answers), acpFallbackLookup(t)); code != 0 {
		t.Fatalf("wizard %d: %s\n%s", code, &errOut, &out)
	}
	requireACPLoopWithOneCodexFallback(t, filepath.Join(f.destination, config.FileName), "other")
}

func TestFallbacksAddAcceptsAnACPPrimary(t *testing.T) {
	f := newSetupFixture(t)
	lookup := acpFallbackLookup(t)
	var out, errOut bytes.Buffer
	if code := setupLoop(env{context.Background(), &out, &errOut}, append(f.args(), "--agent", "acp", "--acp-command", "example-acp-agent"), strings.NewReader(""), lookup); code != 0 {
		t.Fatalf("setup %d: %s", code, &errOut)
	}
	path := filepath.Join(f.destination, config.FileName)
	if code := fallbacksAdd(env{context.Background(), &out, &errOut}, []string{"-c", path, "--non-interactive", "--agent", "codex", "--group", "other"}, strings.NewReader(""), lookup, nil); code != 0 {
		t.Fatalf("fallbacks add %d: %s", code, &errOut)
	}
	requireACPLoopWithOneCodexFallback(t, path, "other")
}

func TestInitNoticesStateWhatFallbacksNeed(t *testing.T) {
	for name, tc := range map[string]struct{ notice, need string }{
		"acp":         {initACPNotice, "Fallbacks and switch-back need an agent that advertises the ACP quota capability"},
		"antigravity": {initAntigravityNotice, "Fallbacks and switch-back need antigravity.model"},
	} {
		if !strings.Contains(tc.notice, tc.need) || strings.Contains(tc.notice, "fallbacks, switch-back") {
			t.Errorf("%s notice = %q", name, tc.notice)
		}
	}
}

func TestInitACPWritesTheModel(t *testing.T) {
	f := newSetupFixture(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (string, error) {
		if name == "example-acp-agent" {
			return self, nil
		}
		return "", exec.ErrNotFound
	}
	run := func(extra ...string) *config.Config {
		t.Helper()
		args := append(f.args(), append([]string{"--agent", "acp", "--acp-command", "example-acp-agent", "--json"}, extra...)...)
		var out, errOut bytes.Buffer
		if code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), lookup); code != 0 {
			t.Fatalf("setup %d: %s %s", code, &out, &errOut)
		}
		cfg, err := config.Load(filepath.Join(f.destination, "looptender.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := run("--model", "example-model-large")
	if cfg.Loop.ACP == nil || cfg.Loop.ACP.Model != "example-model-large" || cfg.Loop.ACP.Effort != "" || cfg.Loop.Agent.Model() != "example-model-large" {
		t.Fatalf("acp = %+v", cfg.Loop.ACP)
	}
	raw, err := os.ReadFile(filepath.Join(f.destination, "looptender.yaml"))
	if err != nil || !strings.Contains(string(raw), "model: example-model-large") {
		t.Fatalf("configuration = %s %v", raw, err)
	}
}

func TestInitACPWithoutAModelWritesNone(t *testing.T) {
	f := newSetupFixture(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (string, error) {
		if name == "example-acp-agent" {
			return self, nil
		}
		return "", exec.ErrNotFound
	}
	args := append(f.args(), "--agent", "acp", "--acp-command", "example-acp-agent", "--json")
	var out, errOut bytes.Buffer
	if code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), lookup); code != 0 {
		t.Fatalf("setup %d: %s %s", code, &out, &errOut)
	}
	raw, err := os.ReadFile(filepath.Join(f.destination, "looptender.yaml"))
	if err != nil || strings.Contains(string(raw), "model:") || strings.Contains(string(raw), "effort:") {
		t.Fatalf("configuration = %s %v", raw, err)
	}
}
