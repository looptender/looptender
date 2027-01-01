package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAntigravityConfigDefaultsAndValidation(t *testing.T) {
	root := t.TempDir()
	yaml := `version: 1
loop:
  name: example-antigravity
  state_dir: state
  adapter: antigravity
  antigravity:
    workdir: project
    sandbox: true
    agent: example-agent
    add_dir:
      - extra
  prompt: Complete the fictional example task.
`
	cfgPath := filepath.Join(root, "loop.yaml")
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := cfg.Loop.Agent
	if a.Antigravity == nil || a.Antigravity.CLI != "agy" || a.Provider != "antigravity" || a.Group != "antigravity" || a.Antigravity.Workdir != filepath.Join(root, "project") || !a.Antigravity.Sandbox || a.Antigravity.Agent != "example-agent" || len(a.Antigravity.AddDirs) != 1 || a.Antigravity.AddDirs[0] != filepath.Join(root, "extra") {
		t.Fatalf("unexpected antigravity config: %+v %+v", a, a.Antigravity)
	}
}

func TestAntigravityRouteListsNeedAModelAndTimingStaysOff(t *testing.T) {
	cases := []struct {
		name  string
		extra string
		want  string
	}{
		{"fallbacks", "  fallbacks: fallbacks.yaml\n", "antigravity.model is required when an Antigravity loop has fallbacks"},
		{"switch_back", "  switch_back:\n    enabled: true\n", "antigravity.model is required when an Antigravity loop has fallbacks"},
		{"timing", "  timing:\n    enabled: true\n", "loop.timing is not supported for Antigravity loops"},
		{"model of no family", "  fallbacks: fallbacks.yaml\n  antigravity_model: example-orchestrator\n", "has no known quota family"},
		{"switch_back with a command probe", "  antigravity_model: gemini-4-carbon\n  switch_back:\n    enabled: true\n  probe:\n    kind: command\n    command: [example-probe]\n", "loop.probe.kind must be antigravity for an Antigravity primary"},
		{"missing workdir", "", "antigravity.workdir is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			workdir := "    workdir: project\n"
			if tc.name == "missing workdir" {
				workdir = ""
			}
			extra, model, _ := strings.Cut(tc.extra, "  antigravity_model: ")
			if model != "" {
				m, rest, _ := strings.Cut(model, "\n")
				workdir += "    model: " + m + "\n"
				extra += rest
			}
			body := "version: 1\nloop:\n  name: example\n  state_dir: state\n  adapter: antigravity\n  antigravity:\n" + workdir + "    cli: agy\n" + extra + "  prompt: Fictional task.\n"
			p := filepath.Join(root, "loop.yaml")
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestAntigravitySchemaAllowsPrimaryAndFallback(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "schema", "looptender.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var loopSchema map[string]any
	if err := json.Unmarshal(raw, &loopSchema); err != nil {
		t.Fatal(err)
	}
	defs := loopSchema["$defs"].(map[string]any)
	if _, ok := defs["antigravity"]; !ok {
		t.Fatal("looptender.schema.json missing $defs.antigravity")
	}

	fbRaw, err := os.ReadFile(filepath.Join("..", "..", "schema", "fallbacks.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fbSchema map[string]any
	if err := json.Unmarshal(fbRaw, &fbSchema); err != nil {
		t.Fatal(err)
	}
	items := fbSchema["properties"].(map[string]any)["candidates"].(map[string]any)["items"].(map[string]any)
	props := items["properties"].(map[string]any)
	if ref, ok := props["antigravity"].(map[string]any); !ok || ref["$ref"] != "#/$defs/antigravity" {
		t.Fatalf("fallbacks.schema.json antigravity=%v, want a reference", props["antigravity"])
	}
	if _, ok := fbSchema["$defs"].(map[string]any)["antigravity"]; !ok {
		t.Fatal("fallbacks.schema.json missing $defs.antigravity")
	}
}

func TestAntigravityPrimaryWithModelTakesFallbacksAndSwitchBack(t *testing.T) {
	root := t.TempDir()
	fb := "version: 1\ncandidates:\n  - id: codex-example\n    adapter: codex\n    provider: codex\n    codex: {workdir: project}\n"
	if err := os.WriteFile(filepath.Join(root, "fallbacks.yaml"), []byte(fb), 0o600); err != nil {
		t.Fatal(err)
	}
	body := "version: 1\nloop:\n  name: example\n  state_dir: state\n  adapter: antigravity\n  antigravity:\n    workdir: project\n    model: gemini-4-carbon\n  fallbacks: fallbacks.yaml\n  switch_back:\n    enabled: true\n  prompt: Fictional task.\n"
	p := filepath.Join(root, "loop.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.Probe.Kind != "antigravity" || cfg.Loop.PrimaryCandidate().ProbeWorkdir() != filepath.Join(root, "project") {
		t.Fatalf("primary probe %+v", cfg.Loop.Probe)
	}
}

func TestAntigravityCandidates(t *testing.T) {
	for name, tc := range map[string]string{
		"valid mode":      "    antigravity: {workdir: /example/project, model: gemini-4-carbon, mode: plan}\n|",
		"empty mode":      "    antigravity: {workdir: /example/project, model: gemini-4-carbon, mode: null}\n|antigravity.mode must be default, accept-edits or plan",
		"with a model":    "    antigravity: {workdir: /example/project, model: gemini-4-carbon}\n|",
		"without a model": "    antigravity: {workdir: /example/project}\n|antigravity.model is required for an Antigravity candidate",
		"opus":            "    antigravity: {workdir: /example/project, model: claude-opus-5-5}\n|Opus is not used on Antigravity",
		"no family":       "    antigravity: {workdir: /example/project, model: example-orchestrator}\n|has no known quota family",
		"command probe":   "    antigravity: {workdir: /example/project, model: gemini-4-carbon}\n    probe: {kind: command, command: [example-probe]}\n|probe.kind must be antigravity for an Antigravity candidate",
		"claude probe":    "    antigravity: {workdir: /example/project, model: gemini-4-carbon}\n    probe: {kind: claude}\n|probe.kind must be antigravity for an Antigravity candidate",
	} {
		t.Run(name, func(t *testing.T) {
			candidate, want, _ := strings.Cut(tc, "|")
			raw := "version: 1\ncandidates:\n  - id: antigravity-example\n    adapter: antigravity\n    provider: antigravity\n" + candidate
			fb, err := ParseFallbacks([]byte(raw))
			if want == "" {
				if err != nil || fb.Candidates[0].Probe.Kind != "antigravity" || fb.Candidates[0].ProbeCLI() != "agy" {
					t.Fatalf("%v %+v", err, fb)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("got %v want %q", err, want)
			}
		})
	}
	raw := "version: 1\ncandidates:\n  - id: codex-example\n    adapter: codex\n    provider: codex\n    codex: {workdir: /example/project}\n    probe: {kind: antigravity}\n"
	if _, err := ParseFallbacks([]byte(raw)); err == nil || !strings.Contains(err.Error(), "probes only an Antigravity candidate") {
		t.Fatalf("got %v", err)
	}
}

func TestAntigravityModelAndEffort(t *testing.T) {
	for name, tc := range map[string]struct {
		model, effort, want string
	}{
		"gemini model":         {"gemini-4-carbon", "medium", ""},
		"third-party sonnet":   {"claude-sonnet-5-5", "", ""},
		"opus refused":         {"claude-opus-5-5", "", "Opus is not used on Antigravity"},
		"opus in any spelling": {"claude-opus", "low", "Opus is not used on Antigravity"},
		"display name":         {"Gemini 4 Carbon", "", "antigravity.model must be"},
		"effort with spaces":   {"", "very high", "antigravity.effort must be"},
	} {
		t.Run(name, func(t *testing.T) {
			a := Agent{Adapter: "antigravity", Antigravity: &Antigravity{Workdir: "/example/project", Model: tc.model, Effort: tc.effort}}
			errs := a.validate("loop.")
			got := ""
			for _, e := range errs {
				got += e.Error() + "\n"
			}
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			if tc.want == "" && (a.Model() != tc.model || a.Effort() != tc.effort) {
				t.Fatalf("model %q effort %q", a.Model(), a.Effort())
			}
		})
	}
	for model, family := range map[string]string{"gemini-4-neon": "gemini", "gemini-pro-orchestrator": "gemini", "claude-sonnet-5-5": "3p", "gpt-example": "3p", "example-model": "", "": ""} {
		if got := AntigravityModelFamily(model); got != family {
			t.Fatalf("%s: %q", model, got)
		}
	}
}

func TestAntigravityMode(t *testing.T) {
	for value, valid := range map[string]bool{"default": true, "plan": true, "accept-edits": true, "auto": false, "skip-permissions": false, "acceptEdits": false, "null": false, "''": false, "[plan]": false, "' plan'": false} {
		t.Run(value, func(t *testing.T) {
			raw := "version: 1\nloop:\n  name: example\n  state_dir: state\n  prompt: example\n  adapter: antigravity\n  antigravity: {workdir: project, mode: " + value + "}\n"
			cfg, err := Parse([]byte(raw))
			if valid {
				if err != nil || !strings.Contains(cfg.Loop.Describe(), "antigravity.mode: "+value) {
					t.Fatalf("mode %s: %v", value, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "antigravity.mode must be default, accept-edits or plan") {
				t.Fatalf("unexpected error %v", err)
			}
		})
	}
}
