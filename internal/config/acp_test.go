package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACPConfigLoadsAndResolvesPaths(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "looptender.yaml")
	body := `version: 1
loop:
  name: example-acp-loop
  state_dir: state
  prompt: Continue the example task.
  adapter: acp
  acp:
    command:
      - ./bin/example-acp-agent
      - --stdio
    workdir: project
    env:
      EXAMPLE_PROFILE: local
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := cfg.Loop.Agent
	if a.Adapter != "acp" || a.Provider != "acp" || a.Group != "acp" {
		t.Fatalf("agent identity = %+v", a)
	}
	if cfg.Loop.Probe.Kind != "acp" {
		t.Fatalf("probe.kind = %q, want acp", cfg.Loop.Probe.Kind)
	}
	if a.ACP == nil {
		t.Fatal("ACP config is nil")
	}
	if len(a.ACP.Command) != 2 || a.ACP.Command[0] != filepath.Join(root, "bin", "example-acp-agent") || a.ACP.Command[1] != "--stdio" {
		t.Fatalf("command = %v", a.ACP.Command)
	}
	if a.ACP.Workdir != filepath.Join(root, "project") {
		t.Fatalf("workdir = %q", a.ACP.Workdir)
	}
	if a.ACP.Env["EXAMPLE_PROFILE"] != "local" {
		t.Fatalf("env = %v", a.ACP.Env)
	}
	primary := cfg.Loop.PrimaryCandidate()
	if primary.ProbeWorkdir() != filepath.Join(root, "project") {
		t.Fatalf("ProbeWorkdir = %q", primary.ProbeWorkdir())
	}
	if primary.ProbeEnv()["EXAMPLE_PROFILE"] != "local" {
		t.Fatalf("ProbeEnv = %v", primary.ProbeEnv())
	}
	if got := a.Describe(); !strings.Contains(got, "acp ") {
		t.Fatalf("Describe = %q", got)
	}
}

func TestACPPrimaryWithFallbacksAndSwitchBack(t *testing.T) {
	body := `version: 1
loop:
  name: example-acp-loop
  state_dir: state
  prompt: Continue the example task.
  adapter: acp
  provider: acp-example
  acp:
    command: [example-acp-agent, --stdio]
    workdir: /example/project
    env:
      EXAMPLE_PROFILE: primary
  fallbacks: fallbacks.yaml
  switch_back:
    enabled: true
`
	cfg, err := Parse([]byte(body))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Loop.Probe.Kind != "acp" {
		t.Fatalf("probe.kind = %q, want acp", cfg.Loop.Probe.Kind)
	}
	if !cfg.Loop.SwitchBack.Enabled || cfg.Loop.Fallbacks != "fallbacks.yaml" {
		t.Fatalf("switch_back/fallbacks = %+v %q", cfg.Loop.SwitchBack, cfg.Loop.Fallbacks)
	}
}

func TestACPConfigValidation(t *testing.T) {
	base := func(acpBlock, extraLoop string) string {
		return "version: 1\nloop:\n  name: example-acp-loop\n  state_dir: state\n  prompt: Continue.\n  adapter: acp\n" + acpBlock + extraLoop
	}
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "missing acp block",
			yaml: base("", ""),
			want: "acp is required for the acp adapter",
		},
		{
			name: "missing command",
			yaml: base("  acp:\n    workdir: /example/project\n", ""),
			want: "acp.command is required",
		},
		{
			name: "empty command list",
			yaml: base("  acp:\n    command: []\n    workdir: /example/project\n", ""),
			want: "acp.command is required",
		},
		{
			name: "blank executable",
			yaml: base("  acp:\n    command: [\"   \", \"--stdio\"]\n    workdir: /example/project\n", ""),
			want: "acp.command[0] must be a non-empty executable name or path",
		},
		{
			name: "empty argument",
			yaml: base("  acp:\n    command: [example-acp-agent, \"\"]\n    workdir: /example/project\n", ""),
			want: "acp.command[1] must be non-empty",
		},
		{
			name: "control character in command",
			yaml: base("  acp:\n    command: [example-acp-agent, \"--flag\\nvalue\"]\n    workdir: /example/project\n", ""),
			want: "acp.command[1] must be valid UTF-8 with no control characters",
		},
		{
			name: "missing workdir",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n", ""),
			want: "acp.workdir is required",
		},
		{
			name: "control character in workdir",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: \"/example/\\nproject\"\n", ""),
			want: "acp.workdir must be valid UTF-8 with no control characters",
		},
		{
			name: "invalid env name",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n    env:\n      \"BAD=NAME\": value\n", ""),
			want: "acp.env: invalid environment variable name",
		},
		{
			name: "control character in env value",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n    env:\n      EXAMPLE_VAR: \"bad\\nvalue\"\n", ""),
			want: "acp.env[\"EXAMPLE_VAR\"] must be valid UTF-8 with no control characters",
		},
		{
			name: "model with a space",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n    model: \"example model\"\n", ""),
			want: "acp.model must be one value the agent offers for its model option",
		},
		{
			name: "effort with a control character",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n    effort: \"high\\n\"\n", ""),
			want: "acp.effort must be one value the agent offers for its thought level option",
		},
		{
			name: "mode is not a setting",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n    mode: auto\n", ""),
			want: "field mode not found",
		},
		{
			name: "free-form options are not a setting",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n    options:\n      example: value\n", ""),
			want: "field options not found",
		},
		{
			name: "unknown field under acp",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n    shell: true\n", ""),
			want: "field shell not found",
		},
		{
			name: "wrong probe kind with fallbacks",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n", "  fallbacks: fallbacks.yaml\n  probe:\n    kind: command\n    command: [example-probe]\n"),
			want: "loop.probe.kind must be acp for an ACP primary",
		},
		{
			name: "wrong probe kind with switch_back",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n", "  fallbacks: fallbacks.yaml\n  switch_back:\n    enabled: true\n  probe:\n    kind: claude\n"),
			want: "loop.probe.kind must be acp for an ACP primary",
		},
		{
			name: "acp probe on non-acp primary",
			yaml: "version: 1\nloop:\n  name: example-codex-loop\n  state_dir: state\n  prompt: Continue.\n  adapter: codex\n  codex:\n    workdir: /example/project\n  fallbacks: fallbacks.yaml\n  switch_back:\n    enabled: true\n  probe:\n    kind: acp\n",
			want: "loop.probe.kind acp probes only an ACP primary",
		},
		{
			name: "switch_at refused",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n", "  fallbacks: fallbacks.yaml\n  switch_at: 0.8\n"),
			want: "loop.switch_at is not supported for acp loops",
		},
		{
			name: "timing refused",
			yaml: base("  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n", "  fallbacks: fallbacks.yaml\n  timing:\n    enabled: true\n    windows: [seven_day]\n"),
			want: "loop.timing is not supported for ACP loops",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestACPCandidateInFallbacks(t *testing.T) {
	raw := []byte(`version: 1
candidates:
  - id: acp-backup
    adapter: acp
    provider: example-acp
    acp:
      command: [example-acp-agent, --stdio]
      workdir: /example/project
      env:
        EXAMPLE_PROFILE: backup
`)
	fb, err := ParseFallbacks(raw)
	if err != nil {
		t.Fatalf("ParseFallbacks: %v", err)
	}
	c := fb.Candidates[0]
	if c.Probe.Kind != "acp" {
		t.Fatalf("probe.kind = %q, want acp", c.Probe.Kind)
	}
	if c.ProbeWorkdir() != "/example/project" || c.ProbeEnv()["EXAMPLE_PROFILE"] != "backup" {
		t.Fatalf("ProbeWorkdir=%q ProbeEnv=%v", c.ProbeWorkdir(), c.ProbeEnv())
	}

	for name, tc := range map[string]struct {
		yaml string
		want string
	}{
		"command probe on acp candidate": {
			yaml: `version: 1
candidates:
  - id: acp-backup
    adapter: acp
    acp:
      command: [example-acp-agent, --stdio]
      workdir: /example/project
    probe:
      kind: command
      command: [example-acp-agent, --version]
`,
			want: "probe.kind must be acp for an ACP candidate",
		},
		"claude probe on acp candidate": {
			yaml: `version: 1
candidates:
  - id: acp-backup
    adapter: acp
    acp:
      command: [example-acp-agent, --stdio]
      workdir: /example/project
    probe:
      kind: claude
`,
			want: "probe.kind must be acp for an ACP candidate",
		},
		"acp probe on codex candidate": {
			yaml: `version: 1
candidates:
  - id: codex-example
    adapter: codex
    provider: codex
    codex:
      workdir: /example/project
    probe:
      kind: acp
`,
			want: "probe.kind acp probes only an ACP candidate",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseFallbacks([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseFallbacks error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestModelPolicyReadsAnACPRoutesModelAndEffort(t *testing.T) {
	loop := func(settings string) string {
		return "version: 1\nloop:\n  name: example-acp-loop\n  state_dir: state\n  prompt: Continue.\n  adapter: acp\n  provider: example-provider\n  acp:\n    command: [example-acp-agent, --stdio]\n    workdir: /example/project\n" + settings + "  model_policy:\n    label: example-policy-2030-01\n    loop:\n      - {provider: example-provider, model: example-model-large, effort: [high]}\n"
	}
	for name, tc := range map[string]struct {
		settings      string
		model, effort string
		want          PolicyVerdict
	}{
		"inside":         {"    model: example-model-large\n    effort: high\n", "example-model-large", "high", PolicyInside},
		"another model":  {"    model: example-model-small\n    effort: high\n", "example-model-small", "high", PolicyOutside},
		"another effort": {"    model: example-model-large\n    effort: low\n", "example-model-large", "low", PolicyOutside},
		"no effort":      {"    model: example-model-large\n", "example-model-large", "", PolicyNotStated},
		"neither":        {"", "", "", PolicyNotStated},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := Parse([]byte(loop(tc.settings)))
			if err != nil {
				t.Fatal(err)
			}
			agent := cfg.Loop.Agent
			if agent.Model() != tc.model || agent.Effort() != tc.effort {
				t.Fatalf("model %q effort %q", agent.Model(), agent.Effort())
			}
			routes := cfg.ModelPolicyRoutes()
			if len(routes) != 1 || routes[0].ID != "primary" || routes[0].Verdict != tc.want {
				t.Fatalf("routes = %+v, want %s", routes, tc.want)
			}
		})
	}
}
